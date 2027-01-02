import json
import unittest
from unittest.mock import Mock, patch

from runbox import Client, FileUpload, RunboxError
from runbox.client import _error


class OutputOptionsTests(unittest.TestCase):
    def _client(self):
        return Client("http://runbox.test", "business", "alice")

    def test_read_text_sends_line_and_token_limits(self):
        with self._client() as client:
            with patch.object(client, "_json", return_value={}) as request:
                client.read_text("main.py", start_line=2, max_lines=3, max_tokens=4)
            url = request.call_args.args[1]
            self.assertIn("max_lines=3", url)
            self.assertIn("max_tokens=4", url)
            self.assertNotIn("max_bytes", url)

    def test_exec_sends_output_options_and_returns_log(self):
        body = (b'{"exit_code":0,"stdout":"ok","files":[],"queue_ms":0,'
                b'"log_path":"work/run.log","output_lines":2,"output_bytes":5,"output_truncated":true}')
        with self._client() as client:
            with patch.object(client._pool, "request", return_value=Mock(status=200, data=body)) as request:
                result = client.exec("true", max_output_lines=10, max_output_tokens=2048, output_log="work/run.log")
            sent = json.loads(request.call_args.kwargs["body"].decode())
            self.assertEqual(sent["max_output_lines"], 10)
            self.assertEqual(sent["max_output_tokens"], 2048)
            self.assertEqual(sent["output_log"], "work/run.log")
            self.assertEqual(result["log_path"], "work/run.log")
            self.assertEqual(result["output_lines"], 2)

    def test_exec_multipart_sends_output_options(self):
        with self._client() as client:
            with patch.object(client, "_multipart", return_value={}) as multipart:
                client.exec("true", files=[FileUpload("files/in.txt", data=b"x")],
                            max_output_lines=3, max_output_tokens=1024, output_log="work/run.log")
            fields = dict(multipart.call_args.args[1])
            self.assertEqual(fields["max_output_lines"], "3")
            self.assertEqual(fields["max_output_tokens"], "1024")
            self.assertEqual(fields["output_log"], "work/run.log")

    def test_session_job_and_stream_send_output_options(self):
        with self._client() as client:
            with patch.object(client, "_json", return_value={}) as call:
                client.exec_session("0" * 32, "pass", max_output_lines=2,
                                    max_output_tokens=100, output_log="work/session.log")
                self.assertEqual(call.call_args.args[2]["max_output_lines"], 2)
                self.assertEqual(call.call_args.args[2]["output_log"], "work/session.log")
            with patch.object(client, "_json", return_value={}) as call:
                client.start_job("true", max_output_lines=4,
                                 max_output_tokens=200, output_log="work/job.log")
                self.assertEqual(call.call_args.args[2]["max_output_lines"], 4)
                self.assertEqual(call.call_args.args[2]["output_log"], "work/job.log")
            response = Mock(status=200)
            response.stream.return_value = iter([b'{"type":"exit","result":{"exit_code":0}}\n'])
            response.__enter__ = Mock(return_value=response)
            response.__exit__ = Mock(return_value=False)
            with patch.object(client._pool, "request", return_value=response) as request:
                events = list(client.exec_stream("true", max_output_lines=5,
                                                 max_output_tokens=300, output_log="work/stream.log"))
            sent = json.loads(request.call_args.kwargs["body"].decode())
            self.assertEqual(sent["max_output_lines"], 5)
            self.assertEqual(sent["output_log"], "work/stream.log")
            self.assertEqual(events, [{"type": "exit", "result": {"exit_code": 0}}])

    def test_error_carries_output_log_metadata(self):
        error = _error(409, json.dumps({
            "code": "timeout", "message": "timed out",
            "log_path": "work/timeout.log", "output_lines": 3, "output_bytes": 24,
            "output_truncated": True, "log_truncated": False,
        }).encode())
        self.assertEqual(error.log_path, "work/timeout.log")
        self.assertEqual(error.output_lines, 3)
        self.assertEqual(error.output_bytes, 24)
        self.assertTrue(error.output_truncated)
        self.assertFalse(error.log_truncated)

    def test_late_failure_envelope_carries_log_metadata(self):
        body = json.dumps({
            "error": {
                "code": "timeout", "message": "timed out", "log_path": "work/late.log",
                "output_lines": 5, "output_bytes": 40, "output_truncated": True,
            },
            "status": 409,
        }).encode()
        with self._client() as client:
            with patch.object(client._pool, "request", return_value=Mock(status=200, data=body)):
                with self.assertRaises(RunboxError) as caught:
                    client.exec("true")
        self.assertEqual(caught.exception.status, 409)
        self.assertEqual(caught.exception.log_path, "work/late.log")
        self.assertEqual(caught.exception.output_lines, 5)
        self.assertEqual(caught.exception.output_bytes, 40)
        self.assertTrue(caught.exception.output_truncated)


if __name__ == "__main__":
    unittest.main()
