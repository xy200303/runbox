"""Inside the disposable Linux container only. No external endpoints or persistent files."""
import concurrent.futures
import contextlib
import datetime
import hashlib
import http.client
import json
import os
import secrets
import subprocess as sp
import sys
import tempfile
import threading
import time

CLOCK = time.perf_counter_ns
ADDR = "127.0.0.1:8099"
TOKEN = secrets.token_hex(32)
TEXT = "/v1/text?path=sample.txt"
RESULT = {"controls": [], "latency_ms": {}, "transfers": [], "concurrency": []}


def ms(t):
    return round((CLOCK() - t) / 1e6, 6)


def require(ok, label):
    if not ok:
        raise RuntimeError(label)


class Client:
    def __init__(self, user="alpha"):
        self.user = user
        self.conn = http.client.HTTPConnection(ADDR, timeout=30)

    def request(self, method, path, body=None, headers=None, auth=True, stream=False):
        opts = {"Content-Type": "text/plain"}
        if auth:
            opts["Authorization"] = "Bearer " + TOKEN
        if self.user:
            opts["X-Runbox-Identity"] = self.user
        if isinstance(body, dict):
            body = json.dumps(body).encode()
            opts["Content-Type"] = "application/json"
        opts.update(headers or {})
        start = CLOCK()
        self.conn.request(method, path, body=body, headers=opts)
        resp = self.conn.getresponse()
        if stream:
            first = resp.readline()
            delay = ms(start)
            raw = first + resp.read()
            elapsed = ms(start)
            events = [json.loads(x) for x in raw.splitlines()]
            require(resp.status == 200 and events[0]["type"] == "stdout" and
                    "".join(x.get("data", "") for x in events) == "AB" and
                    events[-1]["result"]["exit_code"] == 0, "stream")
            return delay, elapsed
        raw = resp.read()
        elapsed = ms(start)
        if "application/json" in resp.getheader("Content-Type", ""):
            raw = json.loads(raw)
        return resp.status, raw, elapsed

    def ok(self, *args, statuses=(200,), **kwargs):
        status, body, duration = self.request(*args, **kwargs)
        require(status in statuses, (args[:2], status, str(body)[:160]))
        return body, duration

    def run(self, command):
        body, duration = self.ok("POST", "/v1/exec", {"command": command})
        require(body["exit_code"] == 0, (command, str(body)[:160]))
        return body["stdout"], duration


@contextlib.contextmanager
def runner(slots, **extra):
    with tempfile.TemporaryDirectory() as root:
        env = dict(os.environ, RUNBOX_ROOT=root, RUNBOX_API_KEY=TOKEN, RUNBOX_ADDR=ADDR,
                   RUNBOX_MAX_CONCURRENCY=str(slots), **extra)
        proc = sp.Popen(["/usr/local/bin/runboxd"], env=env, stdout=sp.DEVNULL, stderr=sp.DEVNULL)
        try:
            for _ in range(150):
                require(proc.poll() is None, "startup failed")
                try:
                    if Client().ok("GET", "/ready")[0]["status"] == "ready":
                        break
                except OSError:
                    pass
                time.sleep(.02)
            else:
                raise RuntimeError("server not ready")
            yield
        finally:
            if proc.poll() is None:
                proc.terminate()
                require(proc.wait(timeout=12) == 0, "shutdown failed")


def controls():
    def check(name, expected, actual):
        record = dict(name=name, expected=expected, observed=actual, passed=expected == actual)
        RESULT["controls"].append(record)
        if not record["passed"]:
            print(record, file=sys.stderr)

    a, b, no = Client(), Client("bravo"), Client(None)
    check("exec_auth", 401, a.request("POST", "/v1/exec", {"command": "true"}, auth=False)[0])
    check("mcp_auth", 401, a.request("POST", "/mcp", {}, auth=False)[0])
    check("terminal_auth", 401, a.request("GET", "/v1/terminal", auth=False)[0])
    check("identity_required", 400, no.request("GET", TEXT)[0])
    check("partial_identity", 400, no.request("GET", TEXT, headers={"X-Runbox-Namespace": "test"})[0])
    check("mixed_identity", 400, a.request("GET", TEXT, headers={
        "X-Runbox-Namespace": "test", "X-Runbox-Principal": "alpha"})[0])
    uids = [int(x.run("id -u")[0]) for x in (a, b)]
    RESULT["uids"] = uids
    check("distinct_nonroot", True, min(uids) > 0 and len(set(uids)) == 2)
    check("readonly_system", 0, a.ok("POST", "/v1/exec", {"command": "test ! -w /usr/local/bin"})[0]["exit_code"])
    check("create", 201, a.request("PUT", TEXT, b"one\none\n")[0])
    check("private_read", 404, b.request("GET", TEXT)[0])
    b.ok("PUT", TEXT, b"two", statuses=(201,))
    check("independent_content", ["one\none\n", "two"], [x.ok("GET", TEXT)[0]["content"] for x in (a, b)])
    check("binary_text", 415, a.request("PUT", TEXT, b"bad\0data")[0])
    check("ambiguous_edit", 409, a.request("PATCH", TEXT, {"edits": [{"old_text": "one", "new_text": "x"}]})[0])
    check("unchanged_on_error", "one\none\n", a.ok("GET", TEXT)[0]["content"])
    a.ok("PATCH", TEXT, {"edits": [{"start_line": 2, "old_text": "one", "new_text": "x"}]})
    check("line_edit", "one\nx\n", a.ok("GET", TEXT)[0]["content"])
    check("invalid_range", 416, a.request("GET", "/v1/path?path=sample.txt", headers={"Range": "bytes=99-"})[0])
    jobs = ["/v1/jobs/" + x.ok("POST", "/v1/jobs", {"command": "sleep 8"}, statuses=(202,))[0]["id"]
            for x in (a, b)]
    check("job_private", 404, b.request("GET", jobs[0])[0])
    check("job_log_private", 404, b.request("GET", jobs[0] + "/output")[0])
    check("job_stop_private", 404, b.request("DELETE", jobs[0])[0])
    check("workspace_busy", 409, a.request("DELETE", "/v1/workspace")[0])
    def reject(user, cmd, code, **args):
        status, body, _ = user.request("POST", "/v1/exec", {"command": cmd, **args})
        check(code, [409, code], [status, body.get("code")])
    reject(Client("third"), "true", "busy")
    check("cancel", ["canceled"] * 2, [x.ok("DELETE", j)[0]["status"] for x, j in zip((a, b), jobs)])
    reject(a, "sleep 3", "timeout", timeout_seconds=1)
    check("slot_released", "ok", a.run("printf ok")[0])
    output = a.run("yes abcd | head -c 4096")[0]
    RESULT["bounded_bytes"] = len(output)
    check("bounded_output", True, len(output) < 1200 and "truncat" in output.lower())
    a.run("head -c 131072 /dev/zero > big")
    reject(a, "true", "quota_exceeded")
    a.ok("DELETE", "/v1/path?path=big", statuses=(200, 204))
    check("quota_recovered", "ok", a.run("printf ok")[0])
    a.ok("DELETE", "/v1/workspace", statuses=(200, 204))
    check("cleanup", 404, a.request("GET", TEXT)[0])
    check("other_preserved", "two", b.ok("GET", TEXT)[0]["content"])


def timings():
    c = Client("bench")
    text = (b"alpha\n" * 682) + b"end\n"
    c.ok("PUT", TEXT, text, statuses=(201,))
    def sample(key, call, expected, n=60):
        samples = RESULT["latency_ms"][key] = []
        for i in range(n + 5):
            value, duration = call()
            require(value == expected, (key, str(value)[:100]))
            if i >= 5:
                samples.append(duration)

    def read():
        body, t = c.ok("GET", TEXT)
        return body["content"], t

    def status():
        body, t = c.ok("GET", "/ready")
        return body["status"], t

    sample("ready", status, "ready")
    sample("read", read, text.decode())
    sample("write", lambda: c.ok("PUT", TEXT, text), {"path": "sample.txt"})
    sample("shell", lambda: c.run("printf ok"), "ok")
    sample("rg", lambda: c.run("rg -n '^end$' sample.txt"), "683:end\n")
    sample("python", lambda: c.run("python3 -c 'print(42)'"), "42\n", 40)
    sample("node", lambda: c.run("node -e 'console.log(42)'"), "42\n", 40)
    for key in ("first", "stream", "submit", "done"):
        RESULT["latency_ms"][key] = []
    for i in range(25):
        first, total = c.request("POST", "/v1/exec/stream", {"command": "printf A; sleep 0.1; printf B"}, stream=True)
        t = CLOCK()
        job, submit = c.ok("POST", "/v1/jobs", {"command": "printf ok"}, statuses=(202,))
        output = ""
        for _ in range(10):
            data, _ = c.ok("GET", "/v1/jobs/" + job["id"] + "/output?wait_ms=2000&offset=" + str(len(output)))
            output += data["output"]
            if data["done"]:
                break
        done = ms(t)
        require(data["done"] and data["status"] == "succeeded" and output == "ok", "job")
        if i >= 5:
            for name, val in zip(("first", "stream", "submit", "done"), (first, total, submit, done)):
                RESULT["latency_ms"][name].append(val)
    print("Latency done", file=sys.stderr)
    for count in (100, 1000, 10000):
        c.run("mkdir -p src && python3 -c 'from pathlib import Path; " +
              f'[Path("src/f"+str(i)).touch() for i in range({count})]' + "'")
        require(int(c.run("ls -1 src | wc -l")[0]) == count, "fixture")
        sample("shell_" + str(count), lambda: c.run("printf ok"), "ok", 30)
        sample("read_" + str(count), read, text.decode(), 30)


def files():
    c = Client("relay")
    boundary = "runbox-bench-3986"
    prefix = (f'--{boundary}\r\nContent-Disposition: form-data; name="file"; filename="file.bin"\r\n'
              "Content-Type: application/octet-stream\r\n\r\n").encode()
    url = "/v1/path?path=files/file.bin"
    mib = 1 << 20
    for size in (1, 8, 16):
        for i in range(12):
            # Alternate payloads to detect a stale read. Hash outside the timed region.
            payload = hashlib.shake_256(f"{size}_{i}".encode()).digest(size * mib)
            digest = hashlib.sha256(payload).hexdigest()
            body = prefix + payload + f"\r\n--{boundary}--\r\n".encode()
            result, upload = c.ok("POST", "/v1/files", body,
                                  {"Content-Type": "multipart/form-data; boundary=" + boundary}, statuses=(200, 201))
            require(result["size"] == len(payload), "file size")
            received, download = c.ok("GET", url)
            require(hashlib.sha256(received).hexdigest() == digest, "hash")
            part, partial = c.ok("GET", url, headers={"Range": "bytes=-1048576"}, statuses=(206,))
            require(part == payload[-mib:], "range")
            if i >= 2:
                RESULT["transfers"].append(dict(mib=size, sha256=digest, upload_ms=upload,
                                                download_ms=download, range_ms=partial, matched=True))
        print(size, "MiB done", file=sys.stderr)


def typesetting():
    c = Client("typeset")
    tex = r"""\documentclass[fontset=fandol]{ctexart}
\begin{document}中文测试 $E=mc^2$\end{document}
"""
    c.ok("PUT", "/v1/text?path=report.tex", tex.encode(), statuses=(201,))
    samples = RESULT["latency_ms"]["xelatex"] = []
    for i in range(11):
        output, elapsed = c.run(
            "xelatex -no-shell-escape -interaction=batchmode -halt-on-error "
            "-output-directory=out report.tex >/dev/null && "
            "pdfinfo out/report.pdf | awk '/^Pages:/ {print $2}'"
        )
        require(output.strip() == "1", "expected one PDF page")
        if i:
            samples.append(elapsed)
    print("Typesetting done", file=sys.stderr)


def workers(slots, clients, shared=False):
    # Match each worker to one persistent HTTP connection. Include the slowest
    # worker in elapsed wall time, and keep rejection latencies separate.
    pool = [Client("worker" + str(0 if shared else i)) for i in range(clients)]
    for c in pool:
        c.run("printf ok")
    for trial in range(5):
        mark = []
        barrier = threading.Barrier(clients, action=lambda: mark.append(CLOCK()))
        def run(c):
            good, busy = [], []
            barrier.wait(timeout=15)
            for _ in range(16):
                status, body, t = c.request("POST", "/v1/exec", {"command": "printf ok"})
                if status == 409 and body["code"] == "busy":
                    busy.append(t)
                else:
                    require(status == 200 and body["exit_code"] == 0 and body["stdout"] == "ok", "execution")
                    good.append(t)
            return good, busy, CLOCK()

        with concurrent.futures.ThreadPoolExecutor(clients) as executor:
            results = list(executor.map(run, pool))
        elapsed = (max(r[2] for r in results) - mark[0]) / 1e9
        success = [t for r in results for t in r[0]]
        rejected = [t for r in results for t in r[1]]
        RESULT["concurrency"].append(dict(slots=slots, clients=clients, shared=shared, trial=trial + 1,
                                          elapsed_s=elapsed, success_ms=success, busy_ms=rejected))
    for c in pool:
        c.conn.close()
    print(slots, clients, shared, "done", file=sys.stderr)


if __name__ == "__main__":
    RESULT["started"] = datetime.datetime.now(datetime.timezone.utc).isoformat()
    RESULT["software"] = {name: sp.check_output([name, "--version"], text=True).splitlines()[0]
                          for name in ("python3", "node", "rg", "xelatex")}
    with runner(2, RUNBOX_MAX_STDOUT_BYTES="1024", RUNBOX_QUOTA_BYTES="65536"):
        controls()
    with runner(2):
        RESULT["limits"] = Client().ok("GET", "/v1/capabilities")[0]["limits"]
        timings()
        files()
        typesetting()
        for n in (1, 2, 4, 8, 16):
            workers(2, n)
    with runner(8):
        for n in (1, 2, 4, 8, 16):
            workers(8, n)
        workers(8, 8, shared=True)
    RESULT["finished"] = datetime.datetime.now(datetime.timezone.utc).isoformat()
    print(json.dumps(RESULT))
