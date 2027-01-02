from io import BytesIO
import json
import os
from pathlib import Path
import tempfile
import unittest
from unittest.mock import Mock, patch

from inspect_ai import eval as inspect_eval
from inspect_ai.util import (
    OutputLimitExceededError,
    SandboxTimeoutError,
    SandboxUserUnsupportedError,
    override_sandbox_output_limit,
)
from runbox import RunboxError

from runbox_inspect import (
    RunboxSandboxConfig,
    RunboxSandboxEnvironment,
    relative,
    validate_origin,
)
from workspace_task import workspace


class _FakeStream(BytesIO):
    pass


class _InMemoryRunboxClient:
    """Minimal in-memory Runbox Client double for offline Inspect AI eval checks."""

    instances: list["_InMemoryRunboxClient"] = []

    def __init__(self, base_url, token, *, identity=None, group=None, namespace=None, isolation=None):
        self.base_url = base_url
        self.token = token
        self.identity = identity
        self.group = group
        self.namespace = namespace
        self.isolation = isolation
        self.files: dict[str, bytes] = {}
        self.deleted = False
        self.closed = False
        self.__class__.instances.append(self)

    def upload(self, path: str, data: bytes):
        self.files[path] = bytes(data)
        return {"path": path, "size": len(data)}

    def open_path(self, path: str):
        if path not in self.files:
            raise RunboxError(404, "not_found", "file not found")
        return _FakeStream(self.files[path])

    def list(self, path: str = ""):
        return []

    def exec(self, command: str, timeout: int = 60, *, secrets=None, skip_outputs: bool = False):
        if "input.txt" in command and "answer.txt" in command:
            a, b = map(int, self.files["input.txt"].decode("utf-8").split())
            self.files["answer.txt"] = f"{a * b}\n".encode("utf-8")
            return {"stdout": "", "exit_code": 0}
        return {"stdout": "", "exit_code": 0}

    def delete_workspace(self):
        self.deleted = True
        self.files.clear()

    def close(self):
        self.closed = True


class RunboxInspectTest(unittest.IsolatedAsyncioTestCase):
    def setUp(self):
        self.client = Mock()
        self.env = RunboxSandboxEnvironment(self.client)

    def test_path_and_origin_boundaries(self):
        self.assertEqual(relative("目录/a b.txt"), "目录/a b.txt")
        self.assertEqual(relative("/workspace/目录/a b.txt"), "目录/a b.txt")
        self.assertEqual(relative("/workspace"), "")
        self.assertEqual(relative("."), "")
        for bad in ("/etc/passwd", "/tmp/setup.sh", "/workspace/../test", "/workspace-2", "x\\y", "C:/x", "a\0b"):
            with self.subTest(path=bad), self.assertRaises(ValueError):
                relative(bad)
        self.assertEqual(validate_origin("http://127.0.0.1:8099"), "http://127.0.0.1:8099")
        self.assertEqual(validate_origin("https://runbox.example.com"), "https://runbox.example.com")
        for bad_url in (
            "http://10.0.0.5:8099",
            "http://user@127.0.0.1:8099",
            "https://runbox.example.com/subpath",
            "https://runbox.example.com?token=1",
        ):
            with self.subTest(url=bad_url), self.assertRaises(ValueError):
                validate_origin(bad_url)

    async def test_unsupported_configs_and_users(self):
        with self.assertRaises(ValueError):
            await RunboxSandboxEnvironment.task_init("demo", "compose.yaml")
        cfg = RunboxSandboxEnvironment.config_deserialize({"group": "eval", "isolation": "shared"})
        self.assertEqual(cfg, RunboxSandboxConfig(group="eval", isolation="shared"))
        with self.assertRaises(SandboxUserUnsupportedError):
            await self.env.exec(["id", "-u"], user="root")
        with self.assertRaises(SandboxUserUnsupportedError):
            await self.env.write_file("a.txt", "x", user="root")
        with self.assertRaises(SandboxUserUnsupportedError):
            await self.env.read_file("a.txt", user="root")

    async def test_exec_arguments_stdin_timeout_and_limits(self):
        self.client.exec.return_value = {"stdout": "hello\n", "exit_code": 2}
        result = await self.env.exec(["echo", "/logs/test"], cwd="/workspace/a b", env={"K": "V"})
        self.assertFalse(result.success)
        self.assertEqual(result.returncode, 2)
        self.assertEqual(result.stdout, "hello\n")
        self.assertEqual(
            self.client.exec.call_args.args[0],
            "cd -- 'a b' || exit 1\necho /logs/test",
        )
        self.assertEqual(self.client.exec.call_args.kwargs["secrets"], {"K": "V"})

        self.client.exec.return_value = {"stdout": "6 7", "exit_code": 0}
        await self.env.exec(["cat"], input="6 7")
        sent = self.client.exec.call_args.args[0]
        self.assertIn("printf '%s' 'NiA3' | base64 -d", sent)

        self.client.exec.return_value = {"stdout": "partial", "timed_out": True}
        with self.assertRaises(SandboxTimeoutError):
            await self.env.exec(["sleep", "60"], timeout=5)

        self.client.exec.return_value = {"stdout": "0123456789", "exit_code": 0}
        with override_sandbox_output_limit(4, "exec"):
            with self.assertRaises(OutputLimitExceededError):
                await self.env.exec(["cat", "large"])

    async def test_file_round_trip_and_error_mapping(self):
        await self.env.write_file("/workspace/sub/hello.txt", "你好\r\nworld")
        self.client.upload.assert_called_once_with("sub/hello.txt", "你好\r\nworld".encode("utf-8"))

        self.client.open_path.return_value = _FakeStream("你好\r\nworld".encode("utf-8"))
        text = await self.env.read_file("sub/hello.txt", text=True)
        self.assertEqual(text, "你好\r\nworld")

        self.client.open_path.return_value = _FakeStream(b"\xff\xfe\x00")
        raw = await self.env.read_file("sub/bin.dat", text=False)
        self.assertEqual(raw, b"\xff\xfe\x00")
        self.client.open_path.return_value = _FakeStream(b"\xff\xfe")
        with self.assertRaises(UnicodeDecodeError):
            await self.env.read_file("sub/bin.dat", text=True)

        self.client.open_path.side_effect = RunboxError(404, "not_found", "file not found")
        with self.assertRaises(FileNotFoundError):
            await self.env.read_file("missing.txt")

        with self.assertRaises(IsADirectoryError):
            await self.env.read_file("/workspace")
        self.client.open_path.side_effect = RunboxError(400, "bad_request", "path must be a regular file")
        self.client.list.return_value = [{"name": "dir", "is_dir": True}]
        with self.assertRaises(IsADirectoryError):
            await self.env.read_file("sub/dir")

        self.client.open_path.side_effect = None
        self.client.open_path.return_value = _FakeStream(b"abcdef")
        with override_sandbox_output_limit(3, "read_file"):
            with self.assertRaises(OutputLimitExceededError):
                await self.env.read_file("sub/hello.txt")

    async def test_cleanup_closes_client_and_surfaces_failure(self):
        self.client.delete_workspace.side_effect = RuntimeError("cleanup failed")
        with self.assertRaisesRegex(RuntimeError, "cleanup failed"):
            await RunboxSandboxEnvironment.sample_cleanup(
                "workspace", None, {"default": self.env}, interrupted=False
            )
        await RunboxSandboxEnvironment.sample_cleanup(
            "workspace", None, {"default": self.env}, interrupted=False
        )
        self.client.delete_workspace.assert_called_once()
        self.client.close.assert_called_once()

    def test_offline_inspect_eval_oracle_and_nop(self):
        _InMemoryRunboxClient.instances.clear()
        with (
            tempfile.TemporaryDirectory() as tmp,
            patch("runbox_inspect.Client", _InMemoryRunboxClient),
            patch.dict(
                os.environ,
                {"RUNBOX_URL": "http://127.0.0.1:8099", "RUNBOX_TOKEN": "rb_test_token"},
                clear=False,
            ),
        ):
            oracle_dir = Path(tmp) / "oracle"
            nop_dir = Path(tmp) / "nop"
            oracle_logs = inspect_eval(
                workspace(mode="oracle"),
                model="mockllm/model",
                display="none",
                log_dir=str(oracle_dir),
                log_format="json",
                log_samples=True,
                score=True,
            )
            nop_logs = inspect_eval(
                workspace(mode="nop"),
                model="mockllm/model",
                display="none",
                log_dir=str(nop_dir),
                log_format="json",
                log_samples=True,
                score=True,
            )
            for folder, expected in ((oracle_dir, 1.0), (nop_dir, 0.0)):
                files = list(folder.glob("*.json"))
                self.assertEqual(len(files), 1)
                payload = json.loads(files[0].read_text(encoding="utf-8"))
                self.assertEqual(payload["status"], "success")
                self.assertEqual(payload["results"]["total_samples"], 1)
                self.assertEqual(payload["results"]["completed_samples"], 1)
                self.assertEqual(
                    payload["results"]["scores"][0]["metrics"]["accuracy"]["value"], expected
                )
        self.assertEqual(oracle_logs[0].status, "success")
        self.assertEqual(nop_logs[0].status, "success")
        self.assertEqual(len(_InMemoryRunboxClient.instances), 2)
        for instance in _InMemoryRunboxClient.instances:
            self.assertTrue(instance.deleted)
            self.assertTrue(instance.closed)
