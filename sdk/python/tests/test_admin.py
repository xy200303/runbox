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
