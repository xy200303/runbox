from pathlib import Path
import tempfile
from types import SimpleNamespace
import unittest
from unittest.mock import Mock

from runbox_env import RunboxEnvironment, child_name, relative


class RunboxEnvironmentTest(unittest.IsolatedAsyncioTestCase):
    def setUp(self):
        self.environment = object.__new__(RunboxEnvironment)
        self.environment.client = Mock()
        self.environment.default_user = None
        self.environment._merge_env = Mock(return_value=None)

    def test_path_boundaries(self):
        self.assertEqual(relative("/workspace/目录/a b.txt"), "目录/a b.txt")
        self.assertEqual(relative("/logs/verifier/reward.txt"), "logs/verifier/reward.txt")
        for path in ("/etc/passwd", "/workspace/../test", "/workspace-2", "x\\y", "C:/x"):
            with self.subTest(path=path), self.assertRaises(ValueError):
                relative(path)
        for name in ("", ".", "..", "/logs", "a/b", "a:b", "nul.txt", "x."):
            with self.subTest(name=name), self.assertRaises(ValueError):
                child_name(name)

    def test_unsupported_task_definition(self):
        env = self.environment
        env.task_env_config = SimpleNamespace(docker_image="runbox:configured", workdir="/workspace")
        env._host_mounts = []
        with tempfile.TemporaryDirectory() as tmp:
            env.environment_dir = Path(tmp)
            env._validate_definition()
            (env.environment_dir / "compose.yml").touch()
            with self.assertRaises(ValueError):
                env._validate_definition()

    async def test_commands_keep_their_original_arguments_and_status(self):
        env = self.environment
        env.client.exec.return_value = {"stdout": "ok", "exit_code": 2}
        result = await env.exec("echo /logs/test", cwd="/workspace/a b")
        self.assertEqual(result.return_code, 2)
        self.assertEqual(env.client.exec.call_args.args[0], "cd -- 'a b' || exit 1\necho /logs/test")
        with self.assertRaises(ValueError):
            await env.exec("whoami", user="root")
        env.client.exec.return_value = {"timed_out": True}
        with self.assertRaises(TimeoutError):
            await env.exec("sleep 60")
        env.client.exec.return_value = {"output_truncated": True}
        with self.assertRaises(RuntimeError):
            await env.exec("cat large")

    async def test_export_rejects_links_and_escaping_entries(self):
        env = self.environment
        with tempfile.TemporaryDirectory() as tmp:
            for entry in [{"name": "../escape", "is_dir": False}, {"name": "link", "is_link": True}]:
                env.client.list.return_value = [entry]
                with self.assertRaises(ValueError):
                    await env.download_dir("/logs", Path(tmp))
            env.client.download_path.assert_not_called()

    async def test_cleanup_failure_is_visible_and_the_client_is_closed(self):
        client = self.environment.client
        client.delete_workspace.side_effect = RuntimeError("unavailable")
        with self.assertRaisesRegex(RuntimeError, "unavailable"):
            await self.environment.stop(delete=True)
        await self.environment.stop(delete=True)
        client.close.assert_called_once()
        client.delete_workspace.assert_called_once()
