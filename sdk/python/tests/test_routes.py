import json
import unittest
from unittest.mock import Mock, patch

from runbox import Client, Identity, Isolation, RunboxError


class RouteTests(unittest.TestCase):
    def test_refresh_only_reads(self):
        with Client("https://control.test", "business", "alice", namespace="a", cluster=True) as client:
            counters = {"resolutions": 0, "reads": 0, "mutations": 0}

            def send(method, url, *, headers, **kwargs):
                self.assertFalse(kwargs["redirect"])
                self.assertFalse(kwargs["retries"])
                if url == "https://control.test/v1/routes/resolve":
                    self.assertEqual(headers["Authorization"], "Bearer business")
                    self.assertEqual(headers["X-Runbox-Identity"], "alice")
                    counters["resolutions"] += 1
                    route = dict(node_id="node", endpoint="https://node.test", expires_in=900,
                                 access_token="worker-" + str(counters["resolutions"]))
                    return Mock(status=200, data=json.dumps(route).encode())
                self.assertTrue(url.startswith("https://node.test/"))
                self.assertNotIn("X-Runbox-Identity", headers)
                self.assertNotIn("X-Runbox-Namespace", headers)
                self.assertTrue(headers["Authorization"].startswith("Bearer worker-"))
                if method == "GET":
                    counters["reads"] += 1
                    if counters["reads"] == 1:
                        return Mock(status=401, data=b"{}")
                    return Mock(status=200, data=b'{"content":"ok"}')
                counters["mutations"] += 1
                raise ConnectionResetError("response lost")

            with patch.object(client._pool, "request", side_effect=send):
                self.assertEqual(client.read_text("x")["content"], "ok")
                self.assertEqual(counters["reads"], 2)
                for selector in (Identity("alice"), Identity("alice", "b"), client.identity):
                    client.resolve(selector)
                self.assertEqual(counters["resolutions"], 4)
                with self.assertRaises(ConnectionResetError):
                    client.exec("echo ok")
                with self.assertRaises(ConnectionResetError):
                    client.write_text("x", "ok")
                self.assertEqual(counters["mutations"], 2)

    def test_reject_unsafe_route(self):
        with Client("https://control.test", "business", "alice", cluster=True) as client:
            for endpoint in ["http://node.test", "https://a@node.test", "https://node.test/path",
                             "https://node.test?next=1", "https://control.test"]:
                route = dict(node_id="node", endpoint=endpoint, access_token="worker", expires_in=900)
                with patch.object(client, "_json", return_value=route):
                    with self.assertRaises(RunboxError):
                        client.resolve()

    def test_primary_origin_and_stateless_one_shot(self):
        with Client("https://control.test", "business", "alice", cluster=True) as client:
            calls = []

            def fake_json(method, path, payload=None, **_kwargs):
                calls.append(payload)
                n = len(calls)
                iso = (payload or {}).get("isolation", "shared")
                st = bool((payload or {}).get("stateless", False))
                return dict(
                    node_id="node_primary_0123456789ab",
                    endpoint="https://control.test",
                    isolation=iso,
                    one_shot=(iso == Isolation.EPHEMERAL or st),
                    stateless=st,
                    access_token=f"tok-{n}",
                    expires_in=900,
                )

            with patch.object(client, "_json", side_effect=fake_json):
                dedicated = client.with_isolation(Isolation.DEDICATED)
                r1 = dedicated.resolve()
                r2 = dedicated.resolve()
                self.assertEqual(r1["access_token"], r2["access_token"])
                self.assertEqual(len(calls), 1)
                self.assertEqual(calls[0], {"isolation": "dedicated"})

                ephemeral = client.with_isolation(Isolation.EPHEMERAL, stateless=True)
                e1 = ephemeral.resolve()
                e2 = ephemeral.resolve()
                self.assertNotEqual(e1["access_token"], e2["access_token"])
                self.assertEqual(len(calls), 3)
