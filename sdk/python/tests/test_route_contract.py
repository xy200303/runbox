import json
import time
import unittest
from concurrent.futures import ThreadPoolExecutor
from itertools import count
from pathlib import Path
from unittest.mock import patch

from runbox import Client


class RouteContractTests(unittest.TestCase):
    def test_concurrent_routes(self):
        path = Path(__file__).resolve().parents[2] / "testdata" / "routes.json"
        for case in json.loads(path.read_text(encoding="utf-8")):
            with self.subTest(case=case["name"]):
                self.check_routes(case)

    def check_routes(self, case):
        sequence = count()

        def lookup(method, path, payload=None, **kwargs):
            self.assertEqual(payload or {}, case["request"])
            i = next(sequence)
            time.sleep(0.03)
            return dict(endpoint="https://worker.test", node_id="worker", expires_in=900,
                        access_token=f"token-{i}", **case["response"])

        with Client("https://control.test", "business", "alice", cluster=True, **case["request"]) as client:
            with patch.object(client, "_json", side_effect=lookup), ThreadPoolExecutor(8) as executor:
                results = list(executor.map(lambda _: client.resolve(), range(8)))
            self.assertEqual(len({r["access_token"] for r in results}), case["count"])
            self.assertEqual(next(sequence), case["count"])
