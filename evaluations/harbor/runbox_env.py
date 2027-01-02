"""Harbor environment for tasks written for a preconfigured Runbox group."""
import asyncio
import os
from pathlib import Path, PurePosixPath, PureWindowsPath
import re
import shlex
from urllib.parse import urlsplit
from uuid import uuid4

from harbor.environments.base import BaseEnvironment, ExecResult
from runbox import Client


def relative(path: str) -> str:
    """Harbor control directories live inside each disposable workspace."""
    p = PurePosixPath(path)
    if "\\" in path or "\0" in path or ".." in p.parts or ":" in path:
        raise ValueError("Invalid workspace path")
    if p.is_absolute():
        if p.parts[1:2] == ("workspace",):
            p = p.relative_to("/workspace")
        elif p.parts[1:2] in (("logs",), ("tests",), ("solution",)):
            p = p.relative_to("/")
        else:
            raise ValueError("Expected /workspace or a Harbor control directory")
    return "" if p == PurePosixPath(".") else str(p)


def child_name(name: str) -> str:
    if (not name or name != relative(name) or "/" in name or
            PureWindowsPath(name).is_reserved() or name.endswith((" ", "."))):
        raise ValueError("Invalid directory entry")
    return name


# Only map Harbor's own shell wrappers. Never rewrite code inside task scripts.
_CONTROL = re.compile(r"(?<![\w./-])/(logs|solution|tests)(?=/|\s|$|['\"])")
_SCRIPT = re.compile(r"\(/(?:solution|tests)/[\w./-]+\) > /logs/[\w./-]+ 2>&1")


class RunboxEnvironment(BaseEnvironment):
    client: Client | None = None

    @staticmethod
    def type() -> str:
        return "runbox"

    def _validate_definition(self):
        if self.task_env_config.docker_image != "runbox:configured":
            raise ValueError("This profile requires the preconfigured Runbox group image")
        build_files = ("Dockerfile", "docker-compose.yaml", "docker-compose.yml", "compose.yaml", "compose.yml")
        if self._host_mounts or self._uses_compose or any((self.environment_dir / f).exists() for f in build_files):
            raise ValueError("Custom builds, mounts and Compose require a different environment")
        if self.task_env_config.workdir not in (None, ".", "/workspace"):
            raise ValueError("Only workspace-root tasks are supported")

    @property
    def workspace(self) -> Client:
        if self.client is None:
            raise RuntimeError("Runbox environment is stopped")
        return self.client

    async def start(self, force_build: bool):
        if force_build or self.client is not None:
            raise ValueError("Expected a fresh workspace on an existing Runbox group")
        url = os.getenv("RUNBOX_URL", "http://127.0.0.1:8099")
        parts = urlsplit(url)
        if (not parts.hostname or parts.username is not None or parts.query or parts.fragment or
                parts.path not in ("", "/") or
                (parts.scheme != "https" and not (
                    parts.scheme == "http" and parts.hostname in ("127.0.0.1", "::1", "localhost")
                ))):
            raise ValueError("Use an HTTPS origin or loopback HTTP")
        self.client = Client(url, os.environ["RUNBOX_TOKEN"], identity="harbor-" + uuid4().hex,
                             group=os.getenv("RUNBOX_GROUP", "default"))
        try:
            await self._mkdir("logs/agent", "logs/verifier", "logs/artifacts")
            await self._upload_environment_dir_after_start()
        except BaseException:
            await self.stop(delete=True)
            raise

    async def stop(self, delete: bool):
        if not self.client:
            return
        client, self.client = self.client, None
        try:
            if delete:
                await asyncio.to_thread(client.delete_workspace)
        finally:
            client.close()

    async def _mkdir(self, *paths):
        result = await self.exec(shlex.join(["mkdir", "-p", "--", *paths]))
        if result.return_code:
            raise OSError("Could not create workspace directories")

    async def exec(self, command, cwd=None, env=None, timeout_sec=None, user=None):
        # Harbor asks for root when staging its own files. All operations still
        # run as the workspace UID. Never grant a requested account switch.
        housekeeping = user == "root" and command.startswith(
            ("mkdir ", "chmod ", "rm ", "find ", "test ", "set -")
        )
        if self._resolve_user(user) is not None and not housekeeping:
            raise ValueError("Runbox uses the workspace UID exclusively")
        if housekeeping or _SCRIPT.fullmatch(command):
            command = _CONTROL.sub(r"./\1", command)
        directory = relative(cwd or ".")
        if directory:
            command = f"cd -- {shlex.quote(directory)} || exit 1\n{command}"
        result = await asyncio.to_thread(
            self.workspace.exec, command, timeout=timeout_sec or 60,
            secrets=self._merge_env(env), skip_outputs=True,
        )
        if result.get("timed_out"):
            raise asyncio.TimeoutError("Runbox command timed out")
        if result.get("output_truncated"):
            raise RuntimeError("Runbox truncated the command output")
        return ExecResult(stdout=result["stdout"], stderr="", return_code=result["exit_code"])

    async def upload_file(self, source_path, target_path):
        source = Path(source_path)
        if source.is_symlink() or source.is_junction() or not source.is_file():
            raise ValueError("Only regular files can be uploaded")
        await asyncio.to_thread(self.workspace.upload_file, relative(target_path), source)

    async def upload_dir(self, source_dir, target_dir):
        source = Path(source_dir)
        if source.is_symlink() or source.is_junction() or not source.is_dir():
            raise ValueError("Expected a directory without symbolic links")
        folder = relative(target_dir)
        if folder:
            await self._mkdir(folder)
        for entry in source.iterdir():
            target = str(PurePosixPath(target_dir) / child_name(entry.name))
            if entry.is_dir():
                await self.upload_dir(entry, target)
            else:
                await self.upload_file(entry, target)

    async def download_file(self, source_path, target_path):
        target = Path(target_path)
        if target.is_symlink() or target.is_junction():
            raise ValueError("Refusing to write through a symbolic link")
        target.parent.mkdir(parents=True, exist_ok=True)
        await asyncio.to_thread(self.workspace.download_path, relative(source_path), target)

    async def download_dir(self, source_dir, target_dir):
        target = Path(target_dir)
        if target.is_symlink() or target.is_junction():
            raise ValueError("Refusing a linked directory")
        target.mkdir(parents=True, exist_ok=True)
        entries = await asyncio.to_thread(self.workspace.list, relative(source_dir))
        for entry in entries:
            if entry.get("is_link"):
                raise ValueError("Cannot export symbolic links")
            name = child_name(entry["name"])
            source = str(PurePosixPath(source_dir) / name)
            if entry["is_dir"]:
                await self.download_dir(source, target / name)
            else:
                await self.download_file(source, target / name)
