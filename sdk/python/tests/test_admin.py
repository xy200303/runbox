import unittest
from unittest.mock import patch

from runbox import AdminClient


class AdminTests(unittest.TestCase):
    def test_separate_transport(self):
        with AdminClient("https://admin.example.test", "admin") as client:
            self.assertFalse(hasattr(client, "exec"))
            with patch.object(client._http._pool, "request") as request:
                request.return_value.status = 200
                request.return_value.data = b'{"tokens":[]}'
                self.assertEqual(client.list_tokens(), [])
                kwargs = request.call_args.kwargs
                self.assertFalse(kwargs["redirect"])
                self.assertFalse(kwargs["retries"])
                self.assertNotIn("X-Runbox-Identity", kwargs["headers"])
                self.assertEqual(kwargs["headers"]["Authorization"], "Bearer admin")
                with self.assertRaises(ValueError):
                    client.revoke_token("tok_/../other")
                request.assert_called_once()

    def test_migrate_workspaces(self):
        with AdminClient("https://admin.example.test", "admin") as client:
            with patch.object(client._http._pool, "request") as request:
                request.return_value.status = 200
                request.return_value.data = (
                    b'{"source_node_id":"node_a","target_node_id":"node_b","moved":2,"bytes":4096}'
                )
                res = client.migrate_workspaces("node_a", target_node_id="node_b", namespace="prod")
                self.assertEqual(res["moved"], 2)
                self.assertEqual(request.call_args.args[0], "POST")
                self.assertTrue(request.call_args.args[1].endswith("/admin/v1/nodes/node_a/migrate"))
                with self.assertRaises(ValueError):
                    client.migrate_workspaces("node_a", target_node_id="bad")

    def test_groups_and_role_token_rotation_grace(self):
        with AdminClient("https://admin.example.test", "admin") as client:
            with patch.object(client._http._pool, "request") as request:
                request.return_value.status = 201
                request.return_value.data = b'{"name":"uni-agent","network_mode":"public_only"}'
                grp = client.create_group("uni-agent", description="Agent sandbox", memory_mb=2048)
                self.assertEqual(grp["name"], "uni-agent")
                self.assertTrue(request.call_args.args[1].endswith("/admin/v1/groups"))

                request.return_value.status = 200
                request.return_value.data = b'{"id":"tok_a81f02c9","token":"rb_a81f02c9_xxx","token_preview":"rb_a81f02c9"}'
                rotated = client.rotate_token("tok_a81f02c9", grace_seconds=300)
                self.assertEqual(rotated["token_preview"], "rb_a81f02c9")
                self.assertIn(b'"grace_seconds": 300', request.call_args.kwargs["body"])
