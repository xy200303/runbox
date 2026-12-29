"""Run the installed Linux binary inside a disposable Runbox image."""

import json
import os
import secrets
import struct
import subprocess
import tempfile
import time
import unittest
from concurrent.futures import ThreadPoolExecutor
from pathlib import Path
from textwrap import dedent
from urllib.error import HTTPError, URLError
from urllib.parse import quote
from urllib.request import Request, urlopen


class RunboxIntegration(unittest.TestCase):
    def setUp(self):
        root = tempfile.TemporaryDirectory()
        self.addCleanup(root.cleanup)
        self.root = Path(root.name)
        self.token = secrets.token_hex(32)
        self.start()

    def start(self, **settings):
        env = dict(
            os.environ,
            RUNBOX_ROOT=str(self.root),
            RUNBOX_ADDR="127.0.0.1:8099",
            RUNBOX_TOKEN=self.token,
            RUNBOX_POOL_ENABLED="false",
            RUNBOX_MAX_BATCH_FILES="1",
            RUNBOX_MAX_BATCH_BYTES="4",
            RUNBOX_SHUTDOWN_TIMEOUT="5s",
            **settings,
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

    def file_request(self, method, path, data=None, headers=None, endpoint="/v1/path"):
        auth = {
            "Authorization": "Bearer " + self.token,
            "X-Runbox-Identity": "alice",
            "Content-Type": "application/octet-stream",
            **(headers or {}),
        }
        target = "http://127.0.0.1:8099" + endpoint + "?path=" + quote(path, safe="")
        req = Request(target, method=method, headers=auth, data=data)
        try:
            with urlopen(req, timeout=15) as response:
                return response.status, response.read()
        except HTTPError as error:
            with error:
                return error.code, error.read()

    def admin(self, token, path="tokens", method="GET", body=None, expected=200, port=8099):
        headers = {"Authorization": "Bearer " + token, "Content-Type": "application/json"}
        request = Request(f"http://127.0.0.1:{port}/admin/v1/" + path, headers=headers,
                          method=method, data=json.dumps(body).encode() if body else None)
        try:
            response = urlopen(request, timeout=10)
        except HTTPError as error:
            response = error
        with response:
            self.assertEqual(response.status, expected)
            self.assertEqual(response.headers["Cache-Control"], "no-store")
            return json.load(response) if response.status != 204 else None

    def test_interpreter_sessions(self):
        def call(method, suffix="", body=None, expected=200, user="alice"):
            headers = {"Authorization": "Bearer " + self.token,
                       "X-Runbox-Identity": user, "Content-Type": "application/json"}
            req = Request("http://127.0.0.1:8099/v1/sessions" + suffix, headers=headers,
                          data=json.dumps(body).encode() if body else None, method=method)
            try:
                response = urlopen(req, timeout=15)
            except HTTPError as error:
                response = error
            with response:
                result = json.load(response)
                self.assertEqual(response.status, expected, result)
                return result

        for runtime, init, run in (("shell", "n=41", 'echo "$((n+1))"'),
                                   ("python", "n=41", "print(n+1)"),
                                   ("node", "const n=41", "console.log(n+1)")):
            with self.subTest(runtime=runtime):
                session = call("POST", body={"runtime": runtime}, expected=201)
                path = "/" + session["id"]
                self.assertEqual(call("GET", path)["status"], "idle")
                call("GET", path, expected=404, user="bob")
                call("POST", path + "/exec", {"code": run}, 404, "bob")
                self.assertEqual(call("POST", path + "/exec", {"code": init})["exit_code"], 0)
                self.assertEqual(self.request("/v1/exec", "printf ok")["stdout"], "ok")
                self.assertEqual(call("POST", path + "/exec", {"code": run})["stdout"], "42\n")
                self.assertEqual(call("DELETE", path)["status"], "closed")
                call("GET", path, expected=404)
        session = call("POST", body={"runtime": "shell"}, expected=201)
        result = call("POST", "/" + session["id"] + "/exec",
                      {"code": "sleep 20", "timeout_seconds": 1}, 409)
        self.assertEqual(result["code"], "timeout")
        self.assertEqual(call("GET")["sessions"], [])

    def test_management_schema_and_cleanup(self):
        self.stop()
        self.start(RUNBOX_ADMIN_ENABLED="true", RUNBOX_ADMIN_ADDR="127.0.0.1:8100")
        spec = self.admin(self.token, "openapi.json", port=8100)
        self.assertEqual(spec["openapi"], "3.1.0")
        paths = list(spec["paths"])
        self.assertTrue(any(p.endswith("/settings/preview") for p in paths))
        self.assertFalse(any("/nodes" in p for p in paths))
        self.request("/v1/exec", "true")
        preview = self.admin(self.token, "settings/preview", "POST", {"retention_seconds": 60}, port=8100)
        self.assertEqual(preview["eligible"], 0)
        self.admin(self.token, "settings/preview", "POST", {"retention_seconds": 0}, 400, port=8100)
        values = {"retention_seconds": 600, "sweep_interval_seconds": 60}
        settings = self.admin(self.token, "settings", "PATCH", values, port=8100)
        for key, value in values.items():
            self.assertEqual(settings["effective"][key], value)
        self.assertGreater(self.admin(self.token, "overview", port=8100)["node"]["gateway"]["admitted"], 0)

    def test_same_identity_parallel_commands_and_files(self):
        # Each command signals that it is inside the sandbox. None can finish
        # until all six are running and an HTTP PUT releases the barrier.
        count = 6
        with ThreadPoolExecutor(max_workers=count) as pool:
            def command(i):
                return self.request("/v1/exec",
                    f"touch barrier-{i}; n=0; while [ ! -f release ]; do "
                    "n=$((n+1)); [ $n -lt 500 ] || exit 44; sleep .02; done; cat release")
            commands = [pool.submit(command, i) for i in range(count)]
            try:
                for _ in range(300):
                    if len(list((self.root / "workspaces").glob("*/barrier-*"))) == count:
                        break
                    for future in commands:
                        if future.done():
                            self.fail(f"command exited before release: {future.result()!r}")
                    time.sleep(.015)
                else:
                    self.fail("same-identity foreground commands were serialized")
                self.assertEqual(self.file_request("GET", "barrier-0"), (200, b""))
                self.assertEqual(self.file_request("PUT", "parallel.txt", b"ok")[0], 201)
                self.assertEqual(self.file_request("GET", "parallel.txt"), (200, b"ok"))
                self.assertEqual(len(list((self.root / "workspaces").iterdir())), 1)
            finally:
                self.assertEqual(self.file_request("PUT", "release", b"go")[0], 201)
            for future in commands:
                self.assertEqual(future.result()["stdout"], "go")

    def test_live_admission_limits(self):
        self.stop()
        settings = {"RUNBOX_ADMIN_ENABLED": "true"}
        self.start(**settings)
        admin = self.token
        def patch(values, expected=200):
            return self.admin(admin, "settings", "PATCH", values, expected)

        self.assertEqual(self.admin(admin, "settings")["effective"]["max_concurrency"], 0)
        patch({"max_concurrency": -1, "max_queue": 4}, 400)
        self.assertEqual(self.admin(admin, "settings")["effective"]["max_queue"], 0)
        patch({"max_identity_concurrency": 1})
        with ThreadPoolExecutor(max_workers=2) as pool:
            running = pool.submit(self.request, "/v1/exec", "touch started; sleep 1.5; printf first")
            for _ in range(150):
                if list((self.root / "workspaces").glob("*/started")):
                    break
                time.sleep(.01)
            else:
                self.fail("first command did not start")
            with self.assertRaises(HTTPError) as busy:
                self.request("/v1/exec", "true")
            self.assertEqual(busy.exception.code, 409)
            busy.exception.close()
            self.assertEqual(self.request("/v1/exec", "printf other", "bob")["stdout"], "other")
            patch({"max_queue": 1, "max_concurrency": 1})
            queued = pool.submit(self.request, "/v1/exec", "printf second")
            for _ in range(80):
                if self.admin(admin, "settings")["effective"]["queued"] == 1:
                    break
                time.sleep(.01)
            else:
                self.fail("request was not queued")
            self.assertEqual(running.result()["stdout"], "first")
            result = queued.result()
            self.assertEqual(result["stdout"], "second")
            self.assertGreater(result["queue_ms"], 0)
        self.stop()
        self.start(**settings)
        view = self.admin(admin, "settings")
        self.assertEqual(view["effective"]["max_queue"], 1)
        self.assertEqual(view["effective"]["max_concurrency"], 1)
        view = patch({"max_queue": None, "max_concurrency": None})
        self.assertEqual(view["effective"]["max_concurrency"], 0)
        self.assertEqual(view["effective"]["max_queue"], 0)
        self.assertEqual(self.admin(admin, "audit")["events"][0]["action"], "settings.update")

    def test_token_lifecycle(self):
        self.stop()
        self.start(RUNBOX_ADMIN_ENABLED="true")
        def access(token, namespace="A"):
            headers = {"Authorization": "Bearer " + token}
            if namespace:
                headers["X-Runbox-Namespace"] = namespace
            return headers
        admin = self.token
        def grant(permission):
            return self.admin(admin, method="POST", body={"purpose": "business",
                              "permissions": [permission], "namespaces": ["A"]}, expected=201)
        writer, reader = grant("files.write"), grant("files.read")
        space = self.admin(admin, method="POST", body={"name": "bi", "isolated": True}, expected=201)
        self.assertRegex(space["token"], r"^rb_[0-9a-f]{8}_")
        self.admin(space["token"], expected=403)
        for other in ("B", None):
            self.assertEqual(self.file_request("PUT", "note", b"x", access(writer["token"], other))[0], 403)
        self.assertFalse(list((self.root / "workspaces").iterdir()))
        self.assertEqual(self.file_request("PUT", "note", b"one", access(writer["token"]))[0], 201)
        self.assertEqual(self.file_request("GET", "note", headers=access(reader["token"])), (200, b"one"))
        self.assertEqual(self.file_request("PUT", "note", b"two", access(reader["token"]))[0], 403)
        self.assertEqual(self.file_request("GET", "note", headers=access(writer["token"]))[0], 403)
        self.assertEqual(len(list((self.root / "workspaces").iterdir())), 1)
        self.admin(admin, "tokens/" + writer["id"], "DELETE", expected=204)
        rotated = self.admin(admin, "tokens/" + space["id"] + "/rotate", "POST")
        self.stop()
        self.start(RUNBOX_ADMIN_ENABLED="1")
        for revoked in (writer["token"], space["token"]):
            self.assertEqual(self.file_request("PUT", "note", b"bad", access(revoked, "bi"))[0], 401)
        self.assertEqual(self.file_request("GET", "note", headers=access(reader["token"])), (200, b"one"))
        self.assertEqual(self.file_request("PUT", "note", b"bi", access(rotated["token"], None))[0], 201)
        audit = self.admin(admin, "audit")
        self.assertTrue({"token.bootstrap", "token.create", "token.rotate", "token.revoke"} <= {e["action"] for e in audit["events"]})
        payload = json.dumps([audit, self.admin(admin)])
        self.assertNotIn("digest", payload)
        for secret in (admin, writer["token"], reader["token"], space["token"], rotated["token"]):
            self.assertNotIn(secret, payload)

    def test_workspace_namespaces(self):
        for namespace, digest in [
            (None, "2bd806c97f0e00af1a1fc3328fa763a9269723c8db8fac4f93af71db186d6e90"),
            ("company-a", "47219734f1e98932d772e12386deb0aee2fcb36b87a00b4cf0e4e874b3ecd0fe"),
            ("company-b", "5dea543f1043e2684db76f60a27f47ddd5ae656cabf3c2f8667891ea945a26b9"),
        ]:
            headers = {"X-Runbox-Namespace": namespace} if namespace else {}
            path = "项目/数据 1.csv"
            self.assertEqual(self.file_request("GET", path, headers=headers)[0], 404)
            folder = self.root / "workspaces" / digest
            self.assertFalse(folder.exists())
            self.assertEqual(self.file_request("PUT", path, digest.encode(), headers)[0], 201)
            self.assertEqual((folder / path).read_text(), digest)
            self.assertEqual(self.file_request("GET", path, headers=headers), (200, digest.encode()))
        self.assertEqual(self.file_request("GET", path, headers={"X-Runbox-Namespace": ""})[0], 400)
        self.assertEqual(self.file_request("GET", path, headers={"X-Runbox-Principal": "x"})[0], 400)

    def test_file_credentials_and_links(self):
        path = "project/locked"
        self.assertEqual(self.file_request("PUT", path, b"one")[0], 201)
        self.assertEqual(self.file_request("PUT", path, b"two")[0], 200)
        identity = self.request("/v1/exec", "id -u; id -g; id -G")["stdout"].splitlines()
        self.assertEqual(len(set(identity)), 1)
        uid = int(identity[0])
        self.assertGreater(uid, 0)
        folder = next((self.root / "workspaces").iterdir())
        for entry in (folder / "project", folder / path):
            self.assertEqual((entry.stat().st_uid, entry.stat().st_gid), (uid, uid))
        self.assertEqual(self.request("/v1/exec",
            "chmod 0400 project/locked && mkdir private && chmod 0500 private && "
            "ln -s project link && ln -s locked project/alias")["exit_code"], 0)
        for endpoint in ("/v1/path", "/v1/text"):
            for target in (path, "private/new"):
                headers = {"Content-Type": "text/plain" if endpoint == "/v1/text" else "application/octet-stream"}
                self.assertEqual(self.file_request("PUT", target, b"bad", headers, endpoint)[0], 403)
        for target in ("link/locked", "project/alias"):
            for method, body in (("GET", None), ("PUT", b"bad")):
                self.assertEqual(self.file_request(method, target, body)[0], 400)
        self.assertEqual(self.file_request("GET", path), (200, b"two"))
        self.assertEqual(self.request("/v1/exec", "chmod 000 project/locked")["exit_code"], 0)
        for endpoint in ("/v1/path", "/v1/archive", "/v1/text"):
            self.assertEqual(self.file_request("GET", path, endpoint=endpoint)[0], 403)
        self.assertEqual(self.request("/v1/exec", "chmod 000 project")["exit_code"], 0)
        self.assertEqual(self.file_request("GET", path)[0], 403)
        self.assertEqual(self.file_request("PUT", "project/new", b"bad")[0], 403)
        self.assertEqual((folder / path).read_bytes(), b"two")
        self.assertFalse(list(folder.rglob(".upload-*")))

    def test_posix_acl_inheritance_and_replacement(self):
        self.assertEqual(self.request("/v1/exec", "mkdir project")["exit_code"], 0)
        folder = next((self.root / "workspaces").iterdir()) / "project"
        # Linux POSIX ACL xattr v2 with an explicit named user and mask.
        undefined = 0xffffffff
        entries = [(1, 7, undefined), (2, 4, 19000), (4, 0, undefined),
                   (16, 4, undefined), (32, 0, undefined)]
        acl = struct.pack("<I", 2) + b"".join(struct.pack("<HHI", *entry) for entry in entries)
        os.setxattr(folder, "system.posix_acl_default", acl)
        self.assertEqual(self.file_request("PUT", "project/acl", b"first")[0], 201)
        target = folder / "acl"
        inherited = os.getxattr(target, "system.posix_acl_access")
        self.assertIn(struct.pack("<HHI", 2, 4, 19000), inherited)
        os.removexattr(folder, "system.posix_acl_default")
        old = target.stat()
        self.assertEqual(self.file_request("PUT", "project/acl", b"second")[0], 200)
        self.assertNotEqual(target.stat().st_ino, old.st_ino)
        self.assertEqual(target.stat().st_mode, old.st_mode)
        self.assertEqual(os.getxattr(target, "system.posix_acl_access"), inherited)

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
        # Default admission never waits for another foreground command.
        self.assertEqual(self.request("/v1/exec", "test ! -e leaked")["exit_code"], 0)
        time.sleep(1.1)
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

    @unittest.skipUnless(os.environ.get("RUNBOX_TEST_VARIANT"), "requires a Runbox image")
    def test_workspace_package_managers(self):
        tools = self.request("/v1/capabilities")["features"]
        for name in ("pip", "npm", "pnpm", "pixi", "uv", "uvx", "mise"):
            self.assertTrue(tools.get(name), name)

        # Make real packages locally so the image tests can run with --network none.
        install = self.request("/v1/exec", dedent(r"""
            set -eu
            test "$(id -u)" -ne 0
            test ! -w /usr/local/bin

            python3 - <<'PY'
            from zipfile import ZipFile
            for tool in ("pip", "uv"):
                name = "check_" + tool
                meta = name + "-1.dist-info/"
                with ZipFile(name + "-1-py3-none-any.whl", "w") as wheel:
                    wheel.writestr(name + ".py", f'def main(): print("{tool}")\n')
                    wheel.writestr(meta + "METADATA", f"Metadata-Version: 2.1\nName: {name}\nVersion: 1\n")
                    wheel.writestr(meta + "WHEEL", "Wheel-Version: 1.0\nRoot-Is-Purelib: true\nTag: py3-none-any\n")
                    wheel.writestr(meta + "entry_points.txt", f"[console_scripts]\nrb-{tool} = {name}:main\n")
                    wheel.writestr(meta + "RECORD", "".join(f"{p},,\n" for p in [*wheel.namelist(), meta + "RECORD"]))
            PY
            python3 -m pip install --no-index ./check_pip-*.whl
            uv tool install --offline --no-index ./check_uv-*.whl
            python3 -m venv .venv
            .venv/bin/pip install --no-index ./check_pip-*.whl
            .venv/bin/rb-pip

            for tool in npm pnpm; do
                mkdir -p package
                printf '{"name":"rb-%s","version":"1.0.0","bin":"app.js"}\n' "$tool" > package/package.json
                printf '#!/usr/bin/env node\nconsole.log("%s")\n' "$tool" > package/app.js
                chmod +x package/app.js
                tar czf "$tool.tgz" package
            done
            npm install --global --offline ./npm.tgz
            pnpm add --global --offline "$PWD/pnpm.tgz"

            mkdir -p local-node/bin
            printf '#!/bin/sh\necho mise\n' > local-node/bin/rb-mise
            chmod +x local-node/bin/rb-mise
            export MISE_OFFLINE=1
            mise link node@22.0.0 "$HOME/local-node"
            mise use --global node@22.0.0

            python3 - <<'PY'
            import hashlib, json, platform, tarfile
            from pathlib import Path
            target = "linux-aarch64" if platform.machine() == "aarch64" else "linux-64"
            folder = Path("channel", target)
            folder.mkdir(parents=True)
            Path("channel/noarch").mkdir()
            Path("channel/noarch/repodata.json").write_text('{"packages":{}}')
            meta = dict(name="rb-pixi", version="1.0.0", build="0", build_number=0, subdir=target, depends=[])
            Path("bin").mkdir()
            Path("bin/rb-pixi").write_text("#!/bin/sh\necho pixi\n")
            Path("bin/rb-pixi").chmod(0o755)
            Path("info").mkdir()
            Path("info/index.json").write_text(json.dumps(meta))
            Path("info/files").write_text("bin/rb-pixi\n")
            pkg = folder / "rb-pixi-1.0.0-0.tar.bz2"
            with tarfile.open(pkg, "w:bz2") as archive:
                archive.add("bin/rb-pixi")
                archive.add("info")
            meta.update(sha256=hashlib.sha256(pkg.read_bytes()).hexdigest(), size=pkg.stat().st_size)
            (folder / "repodata.json").write_text(json.dumps({"packages": {pkg.name: meta}}))
            PY
            pixi global install --channel "file://$PWD/channel" rb-pixi
        """))
        self.assertEqual(install["exit_code"], 0, install)
        self.stop()
        self.start()
        # New daemon, no shell profile, no activation and no network.
        commands = "rb-pip rb-uv rb-npm rb-pnpm rb-mise rb-pixi"
        use = self.request("/v1/exec", f"""
            set -eu
            for cmd in {commands}; do
                case "$(command -v "$cmd")" in "$HOME"/*) ;; *) exit 1 ;; esac
                "$cmd"
            done
        """)
        self.assertEqual(use["exit_code"], 0, use)
        self.assertEqual(use["stdout"].splitlines(), ["pip", "uv", "npm", "pnpm", "mise", "pixi"])
        other = self.request("/v1/exec", f"""
            for cmd in {commands}; do
                if command -v "$cmd"; then exit 1; fi
            done
        """, caller="bob")
        self.assertEqual(other["exit_code"], 0, other)

    @unittest.skipUnless(os.environ.get("RUNBOX_TEST_VARIANT") == "full", "requires full image")
    def test_office_and_video(self):
        tools = self.request("/v1/capabilities")["features"]
        for name in ("libreoffice", "ffmpeg", "ffprobe"):
            self.assertTrue(tools.get(name), name)
        result = self.request("/v1/exec", r"""
            set -eu
            test "$(id -u)" -ne 0
            printf 'Runbox office smoke test\n' > example.txt
            libreoffice --headless --convert-to pdf --outdir out example.txt
            pdftotext out/example.pdf - | grep -F 'Runbox office smoke test'
            ffmpeg -nostdin -v error -f lavfi -i 'color=c=red:s=96x64:r=5:d=1' \
                -f lavfi -i 'color=c=blue:s=96x64:r=5:d=1' \
                -filter_complex '[0:v][1:v]hstack=inputs=2[v]' -map '[v]' \
                -c:v libx264 -threads 1 -pix_fmt yuv420p out/composite.mp4
            ffprobe -v error -select_streams v:0 -show_entries stream=codec_name,width,height,nb_frames \
                -of csv=p=0 out/composite.mp4
        """)
        self.assertEqual(result["exit_code"], 0, result)
        self.assertIn("h264,192,64,5", result["stdout"].splitlines())
        self.assertEqual({f["path"] for f in result["files"]}, {"out/example.pdf", "out/composite.mp4"})

    def test_image_inventory(self):
        variant = os.environ.get("RUNBOX_TEST_VARIANT")
        if not variant:
            self.skipTest("set TEST_VARIANT when testing a release image")
        self.assertIn(variant, ("minimal", "toolbox", "full"))
        required = "git rg fd bat grep sed awk diff patch ctags jq sqlite3 python3 pip uv uvx pixi mise node npm pnpm pdfinfo pdftotext"
        if variant in ("toolbox", "full"):
            required += " gcc g++ make git-lfs shellcheck shfmt pytest black pyflakes3 tsc prettier"
        if variant == "full":
            required += " libreoffice ffmpeg ffprobe pandoc latexmk xelatex lualatex pdflatex kpsewhich fc-list fc-match pdffonts"
            required += " typst fc-scan inkscape convert identify pdftoppm pdftocairo cairosvg fonttools pyftsubset"
        result = self.request("/v1/exec", f"""
            set -e
            for name in {required}; do
                command -v "$name" || {{ echo "missing $name" >&2; exit 1; }}
            done
            test -x /usr/local/bin/runboxd && test -x /usr/local/bin/runbox-exec || {{
                echo "missing runboxd or runbox-exec binary" >&2
                exit 1
            }}
        """)
        self.assertEqual(result["exit_code"], 0, result)

    @unittest.skipUnless(os.environ.get("RUNBOX_TEST_VARIANT") == "full", "requires full image")
    def test_full_typst(self):
        tools = self.request("/v1/capabilities")["features"]
        for name in ("typst", "fc-scan", "pdfinfo", "pdftoppm", "pdftocairo", "pymupdf", "pillow"):
            self.assertTrue(tools.get(name), name)

        result = self.request("/v1/exec", dedent(r"""
            set -eu
            test "$(id -u)" != 0
            typst --version | grep -F 'typst 0.15.1 '
            test -s /usr/local/share/doc/long-cang/OFL.txt
            test -s /usr/local/share/doc/typst/NOTICE
            typst fonts > families
            fc-list -f '%{family}\n' | tr ',' '\n' > system-fonts
            for family in 'Noto Sans CJK SC' 'Noto Serif CJK SC' FandolKai 'FandolFang R' 'Long Cang' \
                          'EB Garamond 12' Inter 'JetBrains Mono'; do
                grep -Fx "$family" families
                grep -Fx "$family" system-fonts
                fc-match -f '%{family}\n' "$family" | tr ',' '\n' | grep -Fx "$family"
            done
            mkdir -p out
            cat > sample.typ <<'TYP'
            #set page(width: 15cm, height: auto, margin: 1cm)
            #set text(font: ("EB Garamond 12", "Noto Sans CJK SC"))
            Runbox 中文混排

            #text(font: "FandolFang R")[仿宋]
            #text(font: "FandolKai")[楷体]
            #text(font: "Long Cang")[手写]
            #metadata("ok") <probe>
            TYP
            for ext in pdf svg png; do
                typst compile sample.typ "out/sample.$ext"
            done
            test "$(typst query sample.typ '<probe>' --field value --one)" = '"ok"'
            pdftotext out/sample.pdf - | grep -F '中文混排'
            pdffonts out/sample.pdf | grep -F FandolFang
            python3 - <<'PY'
            import xml.etree.ElementTree as ET
            import pymupdf
            from PIL import Image
            with pymupdf.open("out/sample.pdf") as doc:
                assert len(doc) == 1 and "Runbox" in doc[0].get_text()
                assert any("LongCang" in row[3] for row in doc[0].get_fonts())
            svg = ET.parse("out/sample.svg").getroot()
            assert svg.tag == "{http://www.w3.org/2000/svg}svg" and len(svg)
            with Image.open("out/sample.png") as im:
                assert im.format == "PNG" and im.width > 100
                im.verify()
            PY
        """))
        self.assertEqual(result["exit_code"], 0, result)

    @unittest.skipUnless(os.environ.get("RUNBOX_TEST_VARIANT") == "full", "requires full image")
    def test_full_workspace_font_and_graphics(self):
        tools = self.request("/v1/capabilities")["features"]
        for name in ("inkscape", "imagemagick", "convert", "identify", "cairosvg", "fonttools", "pyftsubset"):
            self.assertTrue(tools.get(name), name)

        # Give a local copy a unique family name so system fallback cannot pass the test.
        result = self.request("/v1/exec", dedent(r"""
            set -eu
            mkdir -p fonts out
            python3 - "$(fc-match -f '%{file}' 'DejaVu Sans')" <<'PY'
            import sys
            from fontTools.ttLib import TTFont
            with TTFont(sys.argv[1]) as font:
                for record in font["name"].names:
                    if record.nameID in (1, 4, 6, 16, 21):
                        record.string = "RunboxFixture".encode(record.getEncoding())
                font.save("fonts/local.ttf")
            PY
            fc-scan -f '%{family[0]}\n' fonts/local.ttf | grep -Fx RunboxFixture
            typst fonts --font-path fonts | grep -Fx RunboxFixture
            echo '#set text(font: "RunboxFixture")
            Local font' > local.typ
            typst compile --font-path fonts local.typ out/local.pdf
            pdffonts out/local.pdf | grep -F RunboxFixture
            typst fonts > defaults
            if grep -Fx RunboxFixture defaults; then exit 1; fi
            echo '<svg xmlns="http://www.w3.org/2000/svg" width="48" height="24"><rect width="48" height="24" fill="red"/></svg>' > rect.svg
            inkscape rect.svg --export-filename=out/vector.png
            convert out/vector.png -resize 50% out/thumb.png
            test "$(identify -format '%wx%h' out/thumb.png)" = 24x12
            python3 - <<'PY'
            import cairosvg
            from PIL import Image
            cairosvg.svg2png(url="rect.svg", write_to="out/cairo.png")
            for path in ("out/cairo.png", "out/vector.png"):
                with Image.open(path) as image:
                    assert image.size == (48, 24)
                    assert image.convert("RGB").getpixel((12, 12)) == (255, 0, 0)
            PY
        """))
        self.assertEqual(result["exit_code"], 0, result)

    @unittest.skipUnless(os.environ.get("RUNBOX_TEST_VARIANT") == "full", "requires full image")
    def test_full_latex(self):
        tools = self.request("/v1/capabilities")["features"]
        for name in ("xelatex", "lualatex", "pdflatex", "kpsewhich", "fc-list", "fc-match", "pdffonts"):
            self.assertTrue(tools.get(name), name)

        result = self.request("/v1/exec", r"""
            set -e
            fc-list -f '%{family[0]}\n' | sort -u
            fc-match -f '%{family[0]} %{style[0]}\n' 'Noto Serif CJK SC:style=SemiBold'
            fc-match -f '%{family[0]} %{style[0]}\n' 'Noto Sans CJK SC:style=Medium'
        """)
        self.assertEqual(result["exit_code"], 0, result)
        for family in ("Noto Serif CJK SC SemiBold", "Noto Sans CJK SC Medium", "AR PL UKai CN",
                       "EB Garamond", "Linux Libertine O", "Inter", "JetBrains Mono", "Fira Code",
                       "TeX Gyre Termes Math", "Noto Sans Mono", "Carlito", "Caladea"):
            self.assertIn(family, result["stdout"].splitlines())

        # Each pseudocode package defines its own commands or environments.
        documents = {
            "xelatex": r"""
                \documentclass[fontset=none]{ctexart}
                \setCJKmainfont{Noto Serif CJK SC}
                \usepackage{algorithm2e,siunitx,pifont,hyperref}
                \begin{document}
                中文测试 \ding{51} \qty{10}{\milli\second}
                \begin{algorithm}\KwIn{data}Process data\;\end{algorithm}
                \end{document}
            """,
            "lualatex": r"""
                \documentclass[fontset=fandol]{ctexart}
                \usepackage{algorithm,algpseudocode,unicode-math}
                \setmainfont{TeX Gyre Pagella}
                \setmathfont{TeX Gyre Pagella Math}
                \setmonofont{JetBrains Mono}
                \begin{document}
                中文测试 \texttt{code} $E=mc^2$
                \begin{algorithmic}\State Process data\end{algorithmic}
                \end{document}
            """,
            "pdflatex": r"""
                \documentclass{article}
                \usepackage{algorithm,algorithmic}
                \begin{document}
                \begin{algorithmic}\STATE Process data\end{algorithmic}
                \end{document}
            """,
        }
        for engine, source in documents.items():
            with self.subTest(engine=engine):
                status, body = self.file_request("PUT", engine + ".tex", source.encode())
                self.assertLess(status, 300, body)
                result = self.request("/v1/exec", f"""
                    set -e
                    {engine} -interaction=nonstopmode -halt-on-error -file-line-error \\
                      -no-shell-escape {engine}.tex > {engine}.txt || {{ tail -40 {engine}.txt; exit 1; }}
                    pdffonts {engine}.pdf > fonts.txt
                    cat fonts.txt
                    awk 'NR > 2 && $(NF-4) != "yes" {{exit 1}}' fonts.txt
                    pdftotext {engine}.pdf -
                """)
                self.assertEqual(result["exit_code"], 0, result)
                output = result["stdout"]
                self.assertIn("Process data", output)
                if engine != "pdflatex":
                    self.assertIn("中文测试", output.replace(" ", ""))
                if engine == "xelatex":
                    # XeTeX may use the collection's first PostScript name for every region.
                    self.assertIn("NotoSerifCJK", output)
                    self.assertIn("Dingbats", output)
                if engine == "lualatex":
                    self.assertIn("TeXGyrePagellaMath", output)
                    self.assertIn("JetBrainsMono", output)

    def test_full_image(self):
        tools = self.request("/v1/capabilities")["features"]
        if os.environ.get("RUNBOX_TEST_VARIANT") == "full":
            self.assertTrue(tools.get("libreoffice"), "full image requires LibreOffice")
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
