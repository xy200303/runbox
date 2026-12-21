"""Run the installed Linux binary inside a disposable Runbox image."""

import json
import os
import secrets
import subprocess
import tempfile
import time
import unittest
from concurrent.futures import ThreadPoolExecutor
from pathlib import Path
from urllib.error import HTTPError, URLError
from urllib.request import Request, urlopen


class RunboxIntegration(unittest.TestCase):
    def setUp(self):
        root = tempfile.TemporaryDirectory()
        self.addCleanup(root.cleanup)
        self.root = Path(root.name)
        self.token = secrets.token_hex(32)
        self.start()

    def start(self):
        env = dict(
            os.environ,
            RUNBOX_ROOT=str(self.root),
            RUNBOX_ADDR="127.0.0.1:8099",
            RUNBOX_API_KEY=self.token,
            RUNBOX_MAX_BATCH_FILES="1",
            RUNBOX_MAX_BATCH_BYTES="4",
            RUNBOX_SHUTDOWN_TIMEOUT="5s",
        )
        self.proc = subprocess.Popen(["/usr/local/bin/runboxd"], env=env)
        self.addCleanup(self.stop)
        for _ in range(100):
            self.assertIsNone(self.proc.poll(), "runner exited during startup")
            try:
                if self.request("/ready")["status"] == "ready":
                    return
            except URLError:
                pass
            time.sleep(0.05)
        self.fail("runner did not become ready")

    def stop(self):
        if self.proc.poll() is None:
            self.proc.terminate()
            try:
                self.assertEqual(self.proc.wait(timeout=8), 0)
            except subprocess.TimeoutExpired:
                self.proc.kill()
                self.proc.wait()
                self.fail("runner did not stop")

    def request(self, path, command=None, caller="alice"):
        headers = {
            "Authorization": f"Bearer {self.token}",
            "X-Runbox-Identity": caller,
            "Content-Type": "application/json",
        }
        body = json.dumps({"command": command}).encode() if command else None
        request = Request("http://127.0.0.1:8099" + path, data=body, headers=headers)
        with urlopen(request, timeout=45) as response:
            return json.load(response)

    def test_identities_survive_restart(self):
        first = self.request("/v1/exec", "id -u && echo kept > out/result")
        other = self.request("/v1/exec", "id -u && test ! -e out/result", "bob")
        self.assertEqual(first["exit_code"], 0)
        self.assertEqual(other["exit_code"], 0)
        self.assertNotEqual(first["stdout"], other["stdout"])
        self.assertGreater(int(first["stdout"]), 0)
        self.stop()
        self.start()
        again = self.request("/v1/exec", "id -u && cat out/result")
        self.assertEqual(again["stdout"], first["stdout"] + "kept\n")
        self.assertEqual(again["files"], [])

    def test_archive_limits(self):
        limits = self.request("/v1/capabilities")["limits"]
        self.assertEqual(limits["max_batch_files"], 1)
        self.assertEqual(limits["max_batch_bytes"], 4)
        result = self.request("/v1/exec", "printf ab > out/a; printf cd > out/b; printf 12345 > out/c")
        self.assertEqual(result["exit_code"], 0)
        for query in ("path=out/a&path=out/b", "path=out/c"):
            with self.assertRaises(HTTPError) as exc:
                self.request("/v1/archive?" + query)
            self.assertEqual(exc.exception.code, 400)
            exc.exception.close()

    def test_shutdown_drains_execution(self):
        with ThreadPoolExecutor(max_workers=1) as pool:
            result = pool.submit(self.request, "/v1/exec", "touch started && sleep 1 && echo done")
            for _ in range(100):
                if list(self.root.glob("workspaces/*/started")):
                    break
                time.sleep(0.02)
            else:
                self.fail("command never started")
            self.assertFalse(result.done())
            self.stop()
            self.assertEqual(result.result()["stdout"], "done\n")

    def test_text_api(self):
        def text(method, path, body=None):
            headers = {
                "Authorization": f"Bearer {self.token}",
                "X-Runbox-Identity": "alice",
                "Content-Type": "application/json" if method == "PATCH" else "text/plain",
            }
            request = Request(
                "http://127.0.0.1:8099/v1/text?path=" + path,
                data=body, method=method, headers=headers,
            )
            with urlopen(request, timeout=5) as response:
                self.assertNotIn("ETag", response.headers)
                return json.load(response)

        path = "src/demo.sh"
        text("PUT", path, "#!/bin/sh\necho 你好\n".encode())
        result = self.request("/v1/exec", "chmod +x src/demo.sh && ln -s /tmp src/link")
        self.assertEqual(result["exit_code"], 0, result)
        page = text("GET", path + "&start_line=2")
        self.assertEqual(page["content"], "echo 你好\n")
        patch = {"edits": [{"old_text": "你好", "new_text": "world"}]}
        text("PATCH", path, json.dumps(patch).encode())
        result = self.request("/v1/exec", "test -w src/demo.sh && ./src/demo.sh")
        self.assertEqual(result["exit_code"], 0, result)
        self.assertEqual(result["stdout"], "world\n")
        text("PUT", path, b"#!/bin/sh\necho overwritten\n")
        self.assertEqual(self.request("/v1/exec", "./src/demo.sh")["stdout"], "overwritten\n")
        with self.assertRaises(HTTPError) as exc:
            text("PUT", "src/link/escape", b"data")
        self.assertEqual(exc.exception.code, 400)
        exc.exception.close()

    def test_detached_jobs_and_stream_cancellation(self):
        # Each request opens and closes its own socket.
        job = self.request("/v1/jobs", "echo started; sleep 0.3; echo finished")
        path = "/v1/jobs/" + job["id"]
        offset, text = 0, ""
        for _ in range(12):
            page = self.request(path + f"/output?offset={offset}&limit=5&wait_ms=2000")
            offset = page["next_offset"]
            text += page["output"]
            if page["done"]:
                break
        self.assertTrue(page["done"])
        self.assertEqual(text, "started\nfinished\n")
        self.assertEqual(self.request(path)["exit_code"], 0)
        with self.assertRaises(HTTPError) as denied:
            self.request(path, caller="bob")
        self.assertEqual(denied.exception.code, 404)
        denied.exception.close()

        headers = {"Authorization": f"Bearer {self.token}", "X-Runbox-Identity": "alice",
                   "Content-Type": "application/json"}
        base = "http://127.0.0.1:8099/v1/"
        body = json.dumps({"command": "sleep 8", "timeout_seconds": 1}).encode()
        with urlopen(Request(base + "jobs", data=body, headers=headers), timeout=5) as response:
            job = json.load(response)
        timed = self.request("/v1/jobs/" + job["id"] + "/output?wait_ms=4000")
        self.assertEqual(timed["status"], "timed_out")
        body = json.dumps({"command": "echo ready; sleep 1; touch leaked"}).encode()
        with urlopen(Request(base + "exec/stream", data=body, headers=headers), timeout=5) as response:
            self.assertEqual(json.loads(response.readline())["data"], "ready\n")
        # The next synchronous command waits for the same workspace lock.
        self.assertEqual(self.request("/v1/exec", "test ! -e leaked")["exit_code"], 0)
        self.request("/v1/exec", "ln -s /etc external")
        with self.assertRaises(HTTPError) as denied:
            urlopen(Request(base + "path?path=external/passwd", headers=headers), timeout=5)
        self.assertEqual(denied.exception.code, 400)
        denied.exception.close()

    def test_standard_file_tools(self):
        tools = self.request("/v1/capabilities")["features"]
        self.assertNotIn("search", tools)
        with self.assertRaises(HTTPError) as missing:
            self.request("/v1/search", "rg --files")
        self.assertEqual(missing.exception.code, 404)
        missing.exception.close()
        for name in ("cat", "nl", "sed", "awk", "tee", "grep", "rg", "fd", "diff", "patch", "ctags"):
            self.assertTrue(tools[name], name)
        result = self.request("/v1/exec", r"""
            set -e
            mkdir -p src
            printf 'one\ntwo\n' > src/example.txt
            cp src/example.txt .tmp/before.txt
            sed -i '2s/^two$/three/' src/example.txt
            rg -q three src
            head -n 1 src/example.txt
            nl -ba -w1 src/example.txt | sed -n '2p'
            diff -u .tmp/before.txt src/example.txt > .tmp/change.patch || test "$?" -eq 1
            patch -s .tmp/before.txt < .tmp/change.patch
            cmp .tmp/before.txt src/example.txt
            python -c 'import requests, yaml'
        """)
        self.assertEqual(result["exit_code"], 0, result)
        self.assertEqual(result["stdout"], "one\n2\tthree\n")

    def test_full_image(self):
        tools = self.request("/v1/capabilities")["features"]
        if not tools.get("libreoffice"):
            self.skipTest("requires the full image")
        for name in ("latexmk", "xelatex", "pdflatex", "pandoc"):
            self.assertTrue(tools[name], name)
        result = self.request("/v1/exec", r"""
            set -e
            node -e 'require("xlsx"); require("csv-parse"); require("dayjs")'
            node --input-type=module -e 'import dayjs from "dayjs"; dayjs()'
            tsc --version
            prettier --version
            python -c 'import numpy, pandas, scipy, sympy, matplotlib, openpyxl, docx, pptx'
            mkdir -p src .tmp/latex
            printf '%s\n' '\documentclass[fontset=fandol]{ctexart}' \
              '\begin{document}中文测试 $E=mc^2$\end{document}' > src/report.tex
            latexmk -norc -xelatex -interaction=nonstopmode -halt-on-error \
              -file-line-error -no-shell-escape -outdir=.tmp/latex src/report.tex
            cp .tmp/latex/report.pdf out/
            pdfinfo out/report.pdf | grep Pages
        """)
        self.assertEqual(result["exit_code"], 0, result)
        self.assertEqual([f["path"] for f in result["files"]], ["out/report.pdf"])


if __name__ == "__main__":
    unittest.main()
