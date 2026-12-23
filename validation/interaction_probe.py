"""Paired short experiments. Run under tini in the disposable benchmark container."""
import datetime
import hashlib
import http.client
import json
import os
import secrets
import sys
from pathlib import Path

from report_probe import Client, runner, require, CLOCK, ms

WARMUP = 5


def paired(count, operations):
    """Rotate which operation goes first. Save all timed results, excluding warm-ups."""
    rows = {key: [] for key in operations}
    keys = list(operations)
    for i in range(-WARMUP, count):
        offset = i % len(keys)
        for key in keys[offset:] + keys[:offset]:
            elapsed = operations[key]()
            if i >= 0:
                rows[key].append(elapsed)
    return rows


def command(client, cmd, expected, skip=False):
    result, elapsed = client.ok("POST", "/v1/exec", {"command": cmd, "skip_outputs": skip})
    require(result["exit_code"] == 0 and result["stdout"] == expected, "command result")
    return elapsed


def interpreters():
    result = {}
    for kind, cmd, code in (
        ("shell", "echo 42", "echo 42"),
        ("python", "python3 -c 'print(42)'", "print(42)"),
        ("node", "node -e 'console.log(42)'", "console.log(42)"),
    ):
        c = Client("session-" + kind)
        # Prepare the workspace before collecting any timings.
        command(c, "true", "")
        rows = {k: [] for k in ("start", "first", "start_first", "close", "exec", "reuse")}
        for i in range(-WARMUP, 30):
            session, start = c.ok("POST", "/v1/sessions", {"runtime": kind}, statuses=(201,))
            url = "/v1/sessions/" + session["id"]

            def invoke():
                body, elapsed = c.ok("POST", url + "/exec", {"code": code})
                require(body["exit_code"] == 0 and body["stdout"] == "42\n", kind)
                return elapsed

            first = invoke()
            if i % 2:
                reuse = invoke()
                fresh = command(c, cmd, "42\n")
            else:
                fresh = command(c, cmd, "42\n")
                reuse = invoke()
            closed, close = c.ok("DELETE", url)
            require(closed["status"] == "closed", "session close")
            if i >= 0:
                for key, val in zip(rows, (start, first, start + first, close, fresh, reuse)):
                    rows[key].append(val)
        result[kind] = rows
        c.conn.close()
        print(kind, "OK", file=sys.stderr)
    return result


def discovery():
    clients = {}
    for n in (0, 100, 1000, 10000):
        c = Client("outputs-" + str(n))
        cmd = ("python3 -c 'from pathlib import Path; "
               f'[Path("out/f"+str(i)).touch() for i in range({n})]' + "'")
        command(c, cmd, "", True)
        command(c, "ls -1 out | wc -l", str(n) + "\n", True)
        clients[n] = c
    rows = paired(30, {f"{n}-{mode}": lambda c=c, mode=mode: command(
        c, "printf ok", "ok", mode == "skip") for n, c in clients.items() for mode in ("scan", "skip")})
    for c in clients.values():
        c.conn.close()
    return rows


def texts():
    c = Client("text-sizes")
    result = {}
    for length in (256, 4096, 65536, 262144):
        path = f"/v1/text?path=sample-{length}.txt"
        counter = 0
        observed = []

        def put():
            nonlocal counter
            counter += 1
            data = str(counter).zfill(length)
            body, elapsed = c.ok("PUT", path, data.encode(), statuses=(200, 201))
            require(body["path"] == path.split("=")[1], "path")
            observed[:] = [data]
            return elapsed

        def get():
            parts = []
            cursor = 0
            elapsed = 0.0
            while True:
                query = path if not cursor else f"{path}&offset={cursor}"
                body, duration = c.ok("GET", query)
                elapsed += duration
                parts.append(body["content"])
                if "next_byte" not in body:
                    break
                require(body["next_byte"] > cursor, "non-advancing offset")
                cursor = body["next_byte"]
            require("".join(parts) == observed[0], f"content {length}")
            return elapsed

        put()
        result[length] = paired(40, {"put": put, "get": get})
        get()
    c.conn.close()
    return result


def connections():
    c = Client("connections")
    def read():
        body, elapsed = c.ok("GET", "/ready")
        require(body["status"] == "ready", "ready")
        return elapsed

    # Separate clients prevent a fresh trial from closing the reused connection.
    other = Client("connections")
    def fresh():
        other.conn.close()
        body, elapsed = other.ok("GET", "/ready")
        require(body["status"] == "ready", "new connection")
        return elapsed

    rows = paired(100, {"keep": read, "new": fresh})
    c.conn.close()
    other.conn.close()
    return rows


def admin_reads(token):
    conn = http.client.HTTPConnection("127.0.0.1:8100", timeout=15)
    def get(path, field):
        t = CLOCK()
        conn.request("GET", "/admin/v1/" + path, headers={"Authorization": "Bearer " + token})
        response = conn.getresponse()
        data = response.read()
        elapsed = ms(t)
        require(response.status == 200 and field in json.loads(data), path)
        return elapsed

    fields = {"overview": "node", "settings": "effective", "openapi.json": "paths"}
    rows = paired(50, {p: lambda p=p, f=f: get(p, f) for p, f in fields.items()})
    conn.close()
    return rows


if __name__ == "__main__":
    admin_token = secrets.token_hex(32)
    samples = {
        "utc": datetime.datetime.now(datetime.timezone.utc).isoformat(),
        "binary_sha256": hashlib.sha256(Path("/usr/local/bin/runboxd").read_bytes()).hexdigest(),
        "image": os.environ["BENCHMARK_IMAGE"],
        "warmup": WARMUP,
        "units": "ms",
    }
    with runner(0, RUNBOX_ADMIN_ENABLED="true", RUNBOX_ADMIN_ADDR="127.0.0.1:8100",
                RUNBOX_ADMIN_TOKEN=admin_token):
        samples["connections"] = connections()
        samples["admin"] = admin_reads(admin_token)
        samples["text"] = texts()
        samples["sessions"] = interpreters()
        samples["outputs"] = discovery()
    print(json.dumps(samples, indent=2))
