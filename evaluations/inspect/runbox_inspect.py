"""Inspect AI sandbox environment for tasks targeting a preconfigured Runbox group."""

from __future__ import annotations

import asyncio
import base64
import os
from pathlib import PurePosixPath
import shlex
from typing import Any, Literal, overload
from urllib.parse import urlsplit
from uuid import uuid4

from inspect_ai.util import (
    ExecResult,
    OutputLimitExceededError,
    SandboxEnvironment,
    SandboxEnvironmentConfigType,
    SandboxEnvironmentLimits,
    SandboxTimeoutError,
    SandboxUnavailableError,
    SandboxUserUnsupportedError,
    sandboxenv,
)
from pydantic import BaseModel, ConfigDict
from runbox import Client, RunboxError

_MAX_INLINE_STDIN = 32 * 1024


def relative(path: str) -> str:
    """Resolve relative or /workspace paths while rejecting escapes."""
    p = PurePosixPath(path)
    if "\\" in path or "\0" in path or ".." in p.parts or ":" in path:
        raise ValueError("Invalid workspace path")
    if p.is_absolute():
        if p.parts[1:2] != ("workspace",):
            raise ValueError("Expected a relative path or /workspace")
        p = p.relative_to("/workspace")
    return "" if p == PurePosixPath(".") else str(p)


def validate_origin(url: str) -> str:
    parts = urlsplit(url)
    if (
        not parts.hostname
        or parts.username is not None
        or parts.query
        or parts.fragment
        or parts.path not in ("", "/")
        or (
            parts.scheme != "https"
            and not (parts.scheme == "http" and parts.hostname in ("127.0.0.1", "::1", "localhost"))
        )
    ):
        raise ValueError("Use an HTTPS origin or loopback HTTP")
    return url


class RunboxSandboxConfig(BaseModel):
    model_config = ConfigDict(extra="forbid", frozen=True)

    group: str | None = None
    namespace: str | None = None
    isolation: str | None = None


def _resolve_config(config: SandboxEnvironmentConfigType | None) -> RunboxSandboxConfig:
    if config is None:
        return RunboxSandboxConfig()
    if isinstance(config, RunboxSandboxConfig):
        return config
    raise ValueError("Custom Dockerfiles, Compose files and foreign configs are not supported")


@sandboxenv(name="runbox")
class RunboxSandboxEnvironment(SandboxEnvironment):
    """Per-sample disposable workspace on an existing Runbox service."""

    def __init__(self, client: Client) -> None:
        super().__init__()
        self.client: Client | None = client

    @property
    def workspace(self) -> Client:
        if self.client is None:
            raise SandboxUnavailableError("Runbox environment is closed")
        return self.client

    @classmethod
    def config_deserialize(cls, config: dict[str, Any]) -> BaseModel:
        return RunboxSandboxConfig(**config)

    @classmethod
    async def task_init(cls, task_name: str, config: SandboxEnvironmentConfigType | None) -> None:
        _resolve_config(config)
        validate_origin(os.getenv("RUNBOX_URL", "http://127.0.0.1:8099"))

    @classmethod
    async def sample_init(
        cls,
        task_name: str,
        config: SandboxEnvironmentConfigType | None,
        metadata: dict[str, str],
    ) -> dict[str, SandboxEnvironment]:
        cfg = _resolve_config(config)
        url = validate_origin(os.getenv("RUNBOX_URL", "http://127.0.0.1:8099"))
        client = Client(
            url,
            os.environ["RUNBOX_TOKEN"],
            identity="inspect-" + uuid4().hex,
            group=cfg.group or os.getenv("RUNBOX_GROUP", "default"),
            namespace=cfg.namespace or os.getenv("RUNBOX_NAMESPACE") or None,
            isolation=cfg.isolation or os.getenv("RUNBOX_ISOLATION") or None,
        )
        return {"default": cls(client)}

    @classmethod
    async def sample_cleanup(
        cls,
        task_name: str,
        config: SandboxEnvironmentConfigType | None,
        environments: dict[str, SandboxEnvironment],
        interrupted: bool,
    ) -> None:
        first_error: BaseException | None = None
        for env in environments.values():
            try:
                await env.as_type(cls).close(delete=True)
            except BaseException as exc:
                if first_error is None:
                    first_error = exc
        if first_error is not None:
            raise first_error

    async def close(self, *, delete: bool) -> None:
        if self.client is None:
            return
        client, self.client = self.client, None
        try:
            if delete:
                await asyncio.to_thread(client.delete_workspace)
        finally:
            client.close()

    async def _is_directory(self, target: str) -> bool:
        if not target:
            return True
        parent, _, name = target.rpartition("/")
        try:
            entries = await asyncio.to_thread(self.workspace.list, parent)
        except RunboxError:
            return False
        return any(entry.get("name") == name and entry.get("is_dir") for entry in entries)

    async def _raise_file_error(self, file: str, target: str, err: RunboxError) -> None:
        if err.status == 404:
            raise FileNotFoundError(file) from err
        if err.status == 400 and "regular file" in err.message.lower():
            if await self._is_directory(target):
                raise IsADirectoryError(file) from err
            raise PermissionError(err.message) from err
        if err.status in (401, 403):
            raise PermissionError(err.message) from err
        if err.status == 413:
            raise OutputLimitExceededError(
                limit_str=SandboxEnvironmentLimits.MAX_READ_FILE_SIZE_STR,
                truncated_output=None,
            ) from err
        if err.status in (502, 503, 504):
            raise SandboxUnavailableError(err.message) from err
        raise err

    async def exec(
        self,
        cmd: list[str],
        input: str | bytes | None = None,
        cwd: str | None = None,
        env: dict[str, str] | None = None,
        user: str | None = None,
        timeout: int | None = None,
        timeout_retry: bool = True,
        concurrency: bool = True,
    ) -> ExecResult[str]:
        if user is not None:
            raise SandboxUserUnsupportedError("Runbox uses the workspace UID exclusively")
        if not cmd:
            raise ValueError("cmd must not be empty")
        directory = relative(cwd or ".")
        command = shlex.join(cmd)
        if directory:
            command = f"cd -- {shlex.quote(directory)} || exit 1\n{command}"
        if input is not None:
            raw = input.encode("utf-8") if isinstance(input, str) else bytes(input)
            if len(raw) > _MAX_INLINE_STDIN:
                raise ValueError(f"exec input exceeds {_MAX_INLINE_STDIN} bytes")
            encoded = base64.b64encode(raw).decode("ascii")
            command = f"printf '%s' '{encoded}' | base64 -d | (\n{command}\n)"
        effective_timeout = timeout if timeout and timeout > 0 else 60
        try:
            result = await asyncio.to_thread(
                self.workspace.exec,
                command,
                timeout=effective_timeout,
                secrets=dict(env) if env else None,
                skip_outputs=True,
            )
        except RunboxError as err:
            if err.status in (401, 403):
                raise PermissionError(err.message) from err
            if err.status in (502, 503, 504):
                raise SandboxUnavailableError(err.message) from err
            raise
        stdout = result.get("stdout", "")
        if result.get("timed_out"):
            raise SandboxTimeoutError(
                f"Runbox command timed out after {effective_timeout} seconds",
                truncated_output=stdout or None,
                reason="command",
            )
        limit = SandboxEnvironmentLimits.MAX_EXEC_OUTPUT_SIZE
        if result.get("output_truncated") or len(stdout.encode("utf-8")) > limit:
            raise OutputLimitExceededError(
                limit_str=SandboxEnvironmentLimits.MAX_EXEC_OUTPUT_SIZE_STR,
                truncated_output=stdout,
            )
        code = int(result["exit_code"])
        return ExecResult(success=code == 0, returncode=code, stdout=stdout, stderr="")

    async def write_file(
        self, file: str, contents: str | bytes, *, user: str | None = None
    ) -> None:
        if user is not None:
            raise SandboxUserUnsupportedError("Runbox uses the workspace UID exclusively")
        target = relative(file)
        if not target:
            raise IsADirectoryError(file)
        payload = contents.encode("utf-8") if isinstance(contents, str) else bytes(contents)
        try:
            await asyncio.to_thread(self.workspace.upload, target, payload)
        except RunboxError as err:
            await self._raise_file_error(file, target, err)

    @overload
    async def read_file(
        self, file: str, text: Literal[True] = True, *, user: str | None = None
    ) -> str: ...

    @overload
    async def read_file(
        self, file: str, text: Literal[False], *, user: str | None = None
    ) -> bytes: ...

    async def read_file(
        self, file: str, text: bool = True, *, user: str | None = None
    ) -> str | bytes:
        if user is not None:
            raise SandboxUserUnsupportedError("Runbox uses the workspace UID exclusively")
        target = relative(file)
        if not target:
            raise IsADirectoryError(file)
        limit = SandboxEnvironmentLimits.MAX_READ_FILE_SIZE

        def _stream() -> bytes:
            response = self.workspace.open_path(target)
            try:
                chunks: list[bytes] = []
                total = 0
                while True:
                    chunk = response.read(65536)
                    if not chunk:
                        return b"".join(chunks)
                    total += len(chunk)
                    if total > limit:
                        raise OutputLimitExceededError(
                            limit_str=SandboxEnvironmentLimits.MAX_READ_FILE_SIZE_STR,
                            truncated_output=None,
                        )
                    chunks.append(chunk)
            finally:
                response.close()

        try:
            data = await asyncio.to_thread(_stream)
        except RunboxError as err:
            await self._raise_file_error(file, target, err)
            raise AssertionError("unreachable")
        return data.decode("utf-8") if text else data
