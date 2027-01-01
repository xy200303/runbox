import unittest
from unittest.mock import Mock, patch

from runbox import Client, RunboxError


class KeepAliveTests(unittest.TestCase):
    """Long requests commit 200 early, pad with newlines and may fail late."""

    def _client(self):
        return Client("http://runbox.test", "business", "alice")

    def test_exec_ignores_keep_alive_newlines(self):
        with self._client() as client:
            body = b'\n\n{"exit_code":3,"stdout":"ok","files":[],"queue_ms":0}'
            with patch.object(client._pool, "request", return_value=Mock(status=200, data=body)):
                self.assertEqual(client.exec("true")["exit_code"], 3)

    def test_exec_raises_late_failure_envelope(self):
        with self._client() as client:
            body = b'\n{"error":{"code":"timeout","message":"command timed out"},"status":409}'
            with patch.object(client._pool, "request", return_value=Mock(status=200, data=body)):
                with self.assertRaises(RunboxError) as caught:
                    client.exec("sleep 9")
            self.assertEqual(caught.exception.status, 409)
            self.assertEqual(caught.exception.code, "timeout")

    def test_exec_stream_skips_heartbeats(self):
        lines = (b'{"type":"heartbeat"}\n{"type":"stdout","data":"hi"}\n'
                 b'{"type":"heartbeat"}\n{"type":"exit","result":{"exit_code":0}}\n')
        response = Mock(status=200)
        response.stream.return_value = iter([lines])
        response.__enter__ = Mock(return_value=response)
        response.__exit__ = Mock(return_value=False)
        with self._client() as client:
            with patch.object(client._pool, "request", return_value=response):
                events = [event["type"] for event in client.exec_stream("echo hi")]
        self.assertEqual(events, ["stdout", "exit"])


if __name__ == "__main__":
    unittest.main()
