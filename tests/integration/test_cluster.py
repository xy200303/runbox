"""Isolated HTTPS cluster test. Uses only loopback ports and disposable Docker volumes."""
import concurrent.futures
import contextlib
import hashlib
import http.client
import json
import os
import secrets
import socket
import ssl
import subprocess
import sys
import tempfile
import time
from pathlib import Path

from test_storage import docker

IMAGE = os.environ.get("TEST_IMAGE", "runbox:ci")
CTRL = "https://controller:8099"
ADMIN = secrets.token_hex(32)
BUSINESS = ADMIN
JOIN, KEY, PASSWORD = "AUTO_REVEAL", secrets.token_hex(32), secrets.token_hex(24)
SCOPE = {"X-Runbox-Identity": "alice", "X-Runbox-Namespace": "acme"}


def unused_port():
    with socket.socket(socket.AF_INET) as sock:
        sock.bind(("127.0.0.1", 0))
        return sock.getsockname()[1]


def eventually(check, seconds=20):
    until = time.monotonic() + seconds
    while time.monotonic() < until:
        try:
            value = check()
            if value:
                return value
        except (OSError, http.client.HTTPException):
            pass
        time.sleep(.15)
    raise AssertionError(f"condition timed out at line {check.__code__.co_firstlineno}")


class Cluster:
    def __init__(self, stack, *, peer_accessible=False):
        self.stack = stack
        self.network = "runbox-check-" + secrets.token_hex(6)
        self.services = {}
        self.volumes = {}
        self.ports = {}
        self.redactions = {ADMIN, BUSINESS, JOIN, KEY, PASSWORD, "private-output", "alice"}
        docker("network", "create", self.network)
        stack.callback(docker, "network", "rm", self.network)
        gw = docker("network", "inspect", self.network, "-f", "{{(index .IPAM.Config 0).Gateway}}").strip() if peer_accessible else ""
        self.host_ip = gw if (peer_accessible and sys.platform == "linux" and gw) else "127.0.0.1"
        san = "DNS:controller,DNS:migration-target,IP:127.0.0.1" + (f",IP:{self.host_ip}" if self.host_ip != "127.0.0.1" else "")
        self.tls = self.volume("tls")
        cert = docker("run", "--rm", "--network", "none", "-v", self.tls + ":/tls",
                      "--entrypoint", "sh", IMAGE, "-ec",
                      "openssl req -x509 -newkey rsa:2048 -nodes -days 2 -subj /CN=controller "
                      f"-addext subjectAltName={san} -keyout /tls/key -out /tls/cert "
                      "2>/dev/null; chmod 600 /tls/key; cat /tls/cert")
        self.ssl = ssl.create_default_context(cadata=cert)
        self.cert_file = Path(stack.enter_context(tempfile.TemporaryDirectory())) / "ca.pem"
        self.cert_file.write_text(cert + "\n", encoding="ascii")
        self.pg = self.run("db", {"POSTGRES_PASSWORD": PASSWORD, "PGDATA": "/tmp/db"},
                           "--tmpfs", "/tmp:rw,size=384m", os.getenv("PG_IMAGE", "postgres:17-alpine"))
        self.cache = self.run("cache", {}, os.getenv("REDIS_IMAGE", "redis:7-alpine"),
                              "redis-server", "--save", "", "--appendonly", "no")
        eventually(lambda: subprocess.call(["docker", "exec", self.pg, "pg_isready", "-U", "postgres", "-h", "127.0.0.1"],
                                          stdout=subprocess.DEVNULL) == 0)

    def volume(self, name):
        if name not in self.volumes:
            value = docker("volume", "create", self.network + "-" + name)
            self.volumes[name] = value
            self.stack.callback(docker, "volume", "rm", value)
        return self.volumes[name]

    def run(self, name, env, *args, host_env=None):
        flags = [arg for key in env for arg in ("-e", key)]
        # During local development a read-only Linux binary can reuse a
        # toolchain image. Release checks always exercise the baked image.
        binary = os.getenv("RUNBOX_TEST_BINARY")
        if binary and IMAGE in args:
            source = Path(binary).resolve(strict=True)
            if not source.is_file():
                raise ValueError("RUNBOX_TEST_BINARY must refer to a Linux executable")
            flags.extend(["--mount", f"type=bind,source={source},target=/usr/local/bin/runboxd,readonly"])
        cid = docker("run", "--pull=never", "-d", "--network", self.network, "--network-alias", name,
                     *flags, *args, env={**os.environ, **(host_env or {}), **env})
        self.services[name] = cid
        self.stack.callback(self.cleanup, name, cid)
        return cid

    def cleanup(self, name, cid):
        if self.services.get(name) == cid:
            self.stop(name)

    def stop(self, name):
        cid = self.services.pop(name)
        docker("stop", "-t", "6", cid)
        logs = subprocess.check_output(["docker", "logs", cid], text=True, stderr=subprocess.STDOUT)
        docker("rm", "-fv", cid)
        assert not any(raw in logs for raw in self.redactions)

    def start_local(self, readonly_token=None):
        self.ports["admin"] = unused_port()
        self.ports["local"] = unused_port()
        cfg = dict(RUNBOX_ROOT="/workspace", RUNBOX_TOKEN=ADMIN, RUNBOX_POOL_ENABLED="false",
                   RUNBOX_ADMIN_ENABLED="true", RUNBOX_ADMIN_ADDR=":8100", RUNBOX_ADDR=":8099",
                   RUNBOX_TLS_CERT="/tls/cert", RUNBOX_TLS_KEY="/tls/key")
        if readonly_token:
            cfg["RUNBOX_READONLY_TOKEN"] = readonly_token
            self.redactions.add(readonly_token)
        caps = ["--cap-add=" + cap for cap in ("CHOWN", "FOWNER", "DAC_OVERRIDE", "SETUID", "SETGID", "KILL")]
        self.run("local", cfg, "--read-only", "--tmpfs", "/tmp:rw,exec,nosuid,size=96m", "--cap-drop", "ALL",
              "--security-opt", "no-new-privileges:true", *caps, "-p", f"{self.host_ip}:{self.ports['admin']}:8100",
              "-p", f"{self.host_ip}:{self.ports['local']}:8099", "-v", self.tls + ":/tls:ro",
              "-v", self.volume("local") + ":/workspace", "--memory", "384m", "--cpus", "1", "--pids-limit", "160", IMAGE)
        self.wait_health("local")

    def reveal_join_token(self):
        tok = self.admin("POST", "cluster/join/reveal")["join_token"]
        self.redactions.add(tok)
        return tok

    def start(self, name, join=JOIN, key=KEY, *, only_start=False, restore=None, advertise=None):
        controller = name == "controller"
        port = self.ports.setdefault(name, unused_port())
        env = dict(RUNBOX_ROOT="/workspace", RUNBOX_POOL_ENABLED="false", RUNBOX_CONTROLLER_URL=CTRL,
                   SSL_CERT_FILE="/tls/cert", RUNBOX_TLS_CERT="/tls/cert", RUNBOX_TLS_KEY="/tls/key",
                   RUNBOX_ADDR=":8099")
        if not controller and join is not None:
            if join == JOIN:
                join = self.reveal_join_token()
            env["RUNBOX_JOIN_TOKEN"] = join
        caps = ["--cap-add=" + cap for cap in ("CHOWN", "FOWNER", "DAC_OVERRIDE", "SETUID", "SETGID", "KILL")]
        args = ["--read-only", "--tmpfs", "/tmp:rw,exec,nosuid,size=96m", "--cap-drop", "ALL",
                "--security-opt", "no-new-privileges:true", *caps, "-p", f"{self.host_ip}:{port}:8099",
                "-v", self.tls + ":/tls:ro", "-v", self.volume(name) + ":/workspace",
                "--memory", "384m", "--cpus", "1", "--pids-limit", "160"]
        if controller:
            admin = self.ports.setdefault("admin", unused_port())
            args += ["-p", f"{self.host_ip}:{admin}:8100"]
            env.update(RUNBOX_ADMIN_ENABLED="true", RUNBOX_ADMIN_ADDR=":8100", RUNBOX_TOKEN=ADMIN,
                       RUNBOX_SCHEDULABLE="false", RUNBOX_ADVERTISE_URL=CTRL,
                       RUNBOX_DB_DRIVER="postgres", RUNBOX_CACHE_DRIVER="redis",
                       RUNBOX_DB_DSN="postgres://postgres:" + PASSWORD + "@db:5432/postgres?sslmode=disable",
                       RUNBOX_REDIS_URL="redis://cache:6379/0")
        else:
            env.update(RUNBOX_ADVERTISE_URL=advertise or self.url(name))
        role = "server" if controller else "worker"
        self.run(name, env, *args, IMAGE, "--role=" + role)
        if not only_start:
            self.wait_health(name)

    def wait_health(self, name):
        try:
            eventually(lambda: self.call(name, "GET", "/health")["status"] == "healthy")
        except Exception:
            logs = docker("logs", self.services[name])
            if not any(value in logs for value in self.redactions):
                print(name, logs[-550:])
            raise

    def url(self, name):
        return f"https://{self.host_ip}:" + str(self.ports[name])

    def call(self, name, method, path, token=None, expected=200, body=None, headers=None):
        with contextlib.closing(http.client.HTTPSConnection(self.host_ip, self.ports[name], timeout=12,
                                                           context=self.ssl)) as conn:
            h = dict(headers or {})
            if token:
                h["Authorization"] = "Bearer " + token
            if isinstance(body, dict):
                body = json.dumps(body).encode()
                h["Content-Type"] = "application/json"
            elif body is not None:
                h["Content-Type"] = "application/octet-stream"
            conn.request(method, path, body=body, headers=h)
            resp = conn.getresponse()
            raw = resp.read()
            if resp.status not in (expected if isinstance(expected, tuple) else (expected,)):
                raise AssertionError((name, method, path.split("?")[0] if "signature=" in path else path, resp.status, expected, raw[:128] if resp.status >= 400 else ""))
            return json.loads(raw) if raw and resp.getheader("Content-Type", "").startswith("application/json") else raw

    def admin(self, method, path, expected=200, body=None):
        return self.call("admin", method, "/admin/v1/" + path, ADMIN, expected, body)

    def nodes(self):
        return self.admin("GET", "nodes")["nodes"]

    def workers(self):
        return [n for n in self.nodes() if not n.get("local")]

    def resolve(self, identity="alice", expected=200, token=BUSINESS):
        return self.call("controller", "POST", "/v1/routes/resolve", token, expected,
                         headers={**SCOPE, "X-Runbox-Identity": identity})

    def metrics(self, name, token):
        text = self.call(name, "GET", "/metrics", token).decode("ascii")
        return {line.split()[0]: float(line.split()[1]) for line in text.splitlines()
                if line.startswith("runbox_") and "{" not in line}

    def query(self, sql):
        return docker("exec", self.pg, "psql", "-At", "-U", "postgres", "-c", sql)


def verify_sdks(c, owner, token):
    env = dict(os.environ, RUNBOX_ADMIN_URL=c.url("admin"), RUNBOX_ADMIN_TOKEN=ADMIN,
               RUNBOX_URL=c.url("controller"), RUNBOX_TOKEN=BUSINESS, WORKER_URL=c.url(owner),
               NODE_EXTRA_CA_CERTS=str(c.cert_file), SSL_CERT_FILE=str(c.cert_file),
               RUNBOX_TEST_CA=str(c.cert_file), NO_PROXY=f"127.0.0.1,localhost,{c.host_ip}")
    for key in ("GOOS", "GOARCH", "CGO_ENABLED"):
        env.pop(key, None)
    for name, command, size in (
        ("Python", [sys.executable, str(Path(__file__).with_name("cluster_sdk.py"))], 6),
        ("Node", ["node", str(Path(__file__).with_name("cluster_sdk.mjs"))], 4),
        ("Go", ["go", "test", "-tags=integration", "-run", "^TestClusterSDK$", "-count=1", "./tests/integration"], 2),
    ):
        before = c.metrics("controller", BUSINESS)["runbox_routes_resolved_total"]
        uploaded = c.metrics(owner, token)["runbox_upload_bytes_total"]
        subprocess.run(command, env=env, check=True, timeout=180)
        after = c.metrics("controller", BUSINESS)["runbox_routes_resolved_total"]
        actual = c.metrics(owner, token)["runbox_upload_bytes_total"] - uploaded
        assert after == before + 1 and actual == 12 * size, (name, after - before, actual)
        print(f"{name} SDK: 12 concurrent uploads, {actual} Worker bytes, 1 resolution, exec, WS, MCP, cross-node monitoring, policy and stop passed", flush=True)


def verify_monitor(c, route):
    # Same business identity, three independent assignments, one more on the
    # second worker. Only the controller knows which namespace owns each hash.
    work = [("acme", route), ("acme", c.resolve("bob"))]
    for namespace in ("other", ""):
        headers = {"X-Runbox-Identity": "alice"}
        if namespace:
            headers["X-Runbox-Namespace"] = namespace
        work.append((namespace, c.call("controller", "POST", "/v1/routes/resolve", BUSINESS, headers=headers)))
    jobs = {}
    for ns, grant in work:
        host = next(k for k in ("alpha", "beta") if c.url(k) == grant["endpoint"])
        job = c.call(host, "POST", "/v1/jobs", grant["access_token"], (200, 201, 202),
                     {"command": "echo private-output; sleep 60", "timeout_seconds": 90})
        jobs[job["id"]] = (host, ns, grant["access_token"])
    manager = c.admin("POST", "tokens", 201, {"purpose": "admin", "namespaces": ["acme"],
                      "permissions": ["monitor.read", "tasks.stop", "audit.read"]})
    c.redactions.add(manager["token"])

    def scoped(path, method="GET", expected=200):
        return c.call("admin", method, "/admin/v1/" + path, manager["token"], expected)

    assert c.admin("GET", "overview")["running_jobs"] == 4
    with concurrent.futures.ThreadPoolExecutor(6) as pool:
        views = list(pool.map(scoped, ["overview", "namespaces", "tasks", "identities?limit=1",
                                       "tasks?namespace=acme", "overview?namespace=acme"]))
    overview, totals, scoped_tasks, first, explicit, again = views
    assert overview["active_identities"] == again["running_jobs"] == overview["running"] == 2
    assert "node" not in overview and not any(view.get("partial") for view in views)
    usage = totals["namespaces"][0].pop("usage")
    assert usage == {"active": 2, "sampled": 0, "network_sampled": 0}, usage
    assert totals["namespaces"] == [{"group": "default", "namespace": "acme", "identities": 2, "running": 2, "queued": 0}], totals
    page = scoped("identities?limit=1&after=" + first["next"])
    assert "next" not in page
    rows = first["identities"] + page["identities"]
    assert len(rows) == len({r["node_id"] for r in rows}) == 2
    assert all(r["group"] == "default" and r["namespace"] == "acme" and r["running"] == 1 and r["last_seen_at"] for r in rows)
    assert scoped_tasks == explicit and len(scoped_tasks["tasks"]) == 2
    assert c.admin("GET", "overview?namespace=")["running_jobs"] == 1
    scoped("nodes", expected=403)
    scoped("overview?namespace=other", expected=403)
    scoped("tasks?namespace=", expected=403)
    all_tasks = c.admin("GET", "tasks")["tasks"]
    assert len(all_tasks) == 4 and len({t["identity_hash"] for t in all_tasks}) == 4
    assert "private-output" not in json.dumps(all_tasks) and "sleep" not in json.dumps(all_tasks)
    for task in all_tasks:
        host, ns, access = jobs[task["job_id"]]
        assert task["group"] == "default" and task["namespace"] == ns and task["id"] == ".".join((task["node_id"], task["identity_hash"], task["job_id"]))
        if ns != "acme":
            scoped("tasks/" + task["id"] + "/stop", "POST", 404)
            assert c.call(host, "GET", "/v1/jobs/" + task["job_id"], access)["status"] == "running"
    a, b = scoped_tasks["tasks"]
    scoped("tasks/" + a["job_id"] + "/stop", "POST", 404)
    scoped("tasks/" + a["id"].replace(a["node_id"], b["node_id"]) + "/stop", "POST", 404)
    scoped("tasks/" + a["id"].replace(a["job_id"], b["job_id"]) + "/stop", "POST", 404)
    assert scoped("overview")["running_jobs"] == 2
    for task in all_tasks:
        path = "tasks/" + task["id"] + "/stop"
        stopped = scoped(path, "POST") if task["namespace"] == "acme" else c.admin("POST", path)
        assert stopped["id"] == task["id"] and stopped["status"] == "canceled"
        host, _, access = jobs[task["job_id"]]
        assert c.call(host, "GET", "/v1/jobs/" + task["job_id"], access)["status"] == "canceled"
    assert c.admin("GET", "overview")["running_jobs"] == 0
    events = [e for e in scoped("audit")["events"] if e["action"] == "task.stop.request"]
    assert all(e["namespaces"] == ["acme"] and e["actor"] == manager["id"] for e in events)
    assert {a["id"], b["id"]}.issubset({e["target"] for e in events})
    print("two-worker monitoring, scoped pagination, three namespaces, stop receipts and audit passed", flush=True)


def verify(c):
    c.start("controller")
    c.admin("PATCH", "cluster/join", body={"approval": "manual"})
    config = c.admin("GET", "cluster/join")
    initial_join = c.reveal_join_token()
    assert config["approval"] == "manual" and config["enabled"] and initial_join not in json.dumps(config)
    for name in ("alpha", "beta"):
        c.volume(name)
    with concurrent.futures.ThreadPoolExecutor(2) as pool:
        list(pool.map(lambda n: c.start(n, join=initial_join), ("alpha", "beta")))
    rows = eventually(lambda: c.workers() if len(c.workers()) == 2 else None)
    assert {row["status"] for row in rows} == {"pending"}
    for key in ("volume_id", "endpoint"):
        registration = dict(volume_id=secrets.token_hex(16), endpoint="https://unused.example", version="0.6.0")
        registration[key] = rows[0][key]
        c.call("controller", "POST", "/cluster/v1/nodes/join", initial_join, 409, registration)
    assert len({row["node_id"] for row in rows}) == len({row["volume_id"] for row in rows}) == 2
    c.resolve(expected=503)
    for row in rows:
        c.admin("POST", "nodes/" + row["node_id"] + "/approve", 204)
    eventually(lambda: all(row["status"] == "ready" for row in c.workers()))
    probe = Path(__file__).resolve().parents[2].joinpath("deploy/docker/healthcheck.sh").read_text(encoding="utf-8")
    for name in ("controller", "alpha", "beta"):
        eventually(lambda: c.call(name, "GET", "/ready", expected=(200, 503))["status"] == "ready")
        subprocess.run(["docker", "exec", "-i", c.services[name], "sh", "-s"], input=probe.encode(), check=True)
    print("concurrent join, approval, heartbeat and local TLS probes passed", flush=True)
    with concurrent.futures.ThreadPoolExecutor(12) as pool:
        routes = list(pool.map(c.resolve, ["alice"] * 12))
    assert len({route["node_id"] for route in routes}) == 1
    assert c.query("select count(*) from assignments") == "1"
    route = routes[0]
    owner = next(name for name in ("alpha", "beta") if c.url(name) == route["endpoint"])
    other = "beta" if owner == "alpha" else "alpha"
    token = route["access_token"]
    assert c.resolve("bob")["endpoint"] == c.url(other)
    c.call(other, "GET", "/v1/list", token, 401)
    c.call(owner, "GET", "/v1/list", token, 403, headers=SCOPE)
    c.call(owner, "GET", "/v1/list", BUSINESS, 401)
    data = os.urandom(1 << 20)
    path = "/v1/path?path=code/sample"
    c.call(owner, "PUT", path, token, 201, data)
    assert c.call(owner, "GET", path, token) == data
    result = c.call(owner, "POST", "/v1/exec", token, body={"command": "sha256sum code/sample; echo private-output"})
    assert result["stdout"].split()[0] == hashlib.sha256(data).hexdigest()
    assert "private-output" in result["stdout"]
    ticket = c.call(owner, "POST", "/v1/transfers", token, 201,
                    {"path": "code/sample", "method": "GET", "max_bytes": len(data)})
    signed = c.call(owner, "POST", "/v1/transfers", token, 201,
                    {"path": "code/sample", "method": "GET", "max_bytes": len(data), "presign": True})
    assert "token" not in signed and signed["url"].startswith(c.url(owner) + "/v1/path?")
    assert token not in signed["url"] and BUSINESS not in signed["url"]
    link = signed["url"].removeprefix(c.url(owner))
    assert c.call(owner, "GET", link) == data
    c.call(owner, "GET", link, expected=401)
    assert c.call(owner, "GET", path, ticket["token"]) == data
    c.call(owner, "GET", path, ticket["token"], 401)
    print("12-way first placement, two workers, scoped JWT, 1 MiB upload, command and download passed", flush=True)
    for size in (1024, 4 << 20):
        payload = os.urandom(size)
        c.call(owner, "PUT", "/v1/path?path=sample", token, 201 if size == 1024 else 200, payload)
        assert c.call(owner, "GET", "/v1/path?path=sample", token) == payload
    cm = c.metrics("controller", BUSINESS)
    wm = c.metrics(owner, token)
    assert cm["runbox_upload_bytes_total"] == cm["runbox_download_bytes_total"] == cm["runbox_exec_total"] == 0
    assert wm["runbox_upload_bytes_total"] == (5 << 20) + 1024
    assert wm["runbox_download_bytes_total"] == (7 << 20) + 1024
    print("Controller file bytes 0, Worker upload", wm["runbox_upload_bytes_total"],
          "download", wm["runbox_download_bytes_total"], flush=True)
    verify_monitor(c, route)
    if os.environ.get("RUNBOX_TEST_SDKS") == "1":
        verify_sdks(c, owner, token)
    if os.environ.get("RUNBOX_CHECK_IMAGE_HEALTH") == "1":
        services = [c.services[k] for k in ("controller", "alpha", "beta")]

        def healthy():
            status = docker("inspect", "--format", "{{.State.Health.Status}}", *services)
            return status.splitlines() == ["healthy"] * len(services)

        eventually(healthy, seconds=65)
        print("Docker image health checks passed on Controller and both Workers over TLS", flush=True)
    # Settings must propagate while authenticated requests continue against the same Worker.
    for maximum in (32, 0):
        c.admin("PATCH", "settings", body={"max_concurrency": maximum or None})

        def applied():
            c.call(owner, "GET", "/v1/list", token)
            return all(n["status"] == "ready" and n["applied"]["max_concurrency"] == maximum for n in c.workers())
        eventually(applied)
    extra = c.admin("POST", "tokens", 201, {"purpose": "business", "permissions": ["files.read"],
                                           "namespaces": ["acme"]})
    alt = c.resolve(token=extra["token"])
    assert alt["node_id"] == route["node_id"]
    limited = alt["access_token"]
    assert c.call(owner, "GET", path, limited) == data
    c.call(owner, "PUT", path, limited, 403, b"x")
    c.call("controller", "POST", "/v1/routes/resolve", extra["token"], 403,
           headers={"X-Runbox-Identity": "alice", "X-Runbox-Namespace": "other"})
    delegated = c.call(owner, "POST", "/v1/transfers", limited, 201,
                       {"path": "code/sample", "method": "GET", "max_bytes": len(data)})
    c.admin("DELETE", "tokens/" + extra["id"], 204)
    c.resolve(token=extra["token"], expected=401)
    eventually(lambda: c.call(owner, "GET", "/v1/list", limited, (200, 401)).get("code") == "unauthorized")
    c.call(owner, "GET", path, delegated["token"], 401)
    assert c.call(owner, "GET", path, token) == data
    def synchronized():
        state = next(t["revocation"] for t in c.admin("GET", "tokens")["tokens"] if t["id"] == extra["id"])
        return state["workers"] >= 2 and state["confirmed"] >= 2
    eventually(synchronized)
    spec = c.admin("GET", "openapi.json")
    assert spec["openapi"] == "3.1.0"
    assert not c.admin("POST", "settings/preview", body={"retention_seconds": 3600}).get("partial")
    fresh = c.resolve()["access_token"]
    assert c.call(owner, "GET", path, fresh) == c.call(owner, "GET", path, token) == data
    print("revocation receipts, administrative OpenAPI and cleanup preview passed", flush=True)
    print("live gateway update, same directory under two tokens, scoped access and revocation passed", flush=True)
    assert docker("exec", c.cache, "redis-cli", "FLUSHDB") == "OK"
    assert c.call(owner, "GET", path, token) == data
    eventually(lambda: all(n["status"] == "ready" for n in c.workers()))
    assert c.resolve()["node_id"] == route["node_id"]
    print("ephemeral Redis loss, continued local access and routing recovery passed", flush=True)
    old_id = config["token_id"]
    rotated = c.admin("POST", "cluster/join/rotate")
    assert rotated["token_id"] != old_id
    registration = dict(volume_id=secrets.token_hex(16), endpoint="https://unused.example", version="0.6.0")
    c.call("controller", "POST", "/cluster/v1/nodes/join", initial_join, 401, registration)
    c.admin("PATCH", "cluster/join", body={"enabled": False})
    new = c.admin("POST", "cluster/join/reveal")["join_token"]
    c.redactions.add(new)
    c.call("controller", "POST", "/cluster/v1/nodes/join", new, 403, registration)
    events = json.dumps(c.admin("GET", "audit"))
    assert initial_join not in events and new not in events and extra["token"] not in events
    assert "join.rotate" in events and "join.reveal" in events and "join.configure" in events
    c.stop("controller")
    assert c.call(owner, "GET", path, token) == data
    c.start("controller")
    assert c.admin("GET", "cluster/join")["token_id"] == rotated["token_id"]
    c.stop(owner)
    c.start(owner, join=None)
    eventually(lambda: c.call(owner, "GET", "/ready", expected=(200, 503))["status"] == "ready")
    recovered = c.resolve()
    assert recovered["node_id"] == route["node_id"]
    assert c.call(owner, "GET", path, recovered["access_token"]) == data
    print("rotation, controller restart and worker restart with original volume passed", flush=True)
    c.admin("POST", "nodes/" + route["node_id"] + "/drain", 204)
    assert c.resolve()["node_id"] == route["node_id"]
    assert c.resolve("charlie")["endpoint"] == c.url(other)
    c.admin("DELETE", "nodes/" + route["node_id"], 409)
    other_row = next(n for n in c.workers() if n["node_id"] != route["node_id"])
    endpoint = c.url(other)
    if c.host_ip == "127.0.0.1":
        # On Docker Desktop the published loopback port belongs to the host,
        # not to the peer container. Verify rollback, then use Docker DNS.
        failure = c.admin("POST", "nodes/" + route["node_id"] + "/migrate", 409,
                          {"target_node_id": other_row["node_id"]})
        assert failure["code"] == "migration_failed"
        original = c.resolve()
        assert original["node_id"] == route["node_id"]
        assert c.call(owner, "GET", path, original["access_token"]) == data
        c.admin("PATCH", "cluster/join", body={"enabled": True})
        other = "migration-target"
        endpoint = "https://migration-target:8099"
        c.start(other, advertise=endpoint)
        other_row = eventually(lambda: next((n for n in c.workers() if n["endpoint"] == endpoint), None))
        c.admin("POST", "nodes/" + other_row["node_id"] + "/approve", 204)
        eventually(lambda: any(n["node_id"] == other_row["node_id"] and n["status"] == "ready"
                               for n in c.workers()))
    migrated = c.admin("POST", "nodes/" + route["node_id"] + "/migrate", 200, {"target_node_id": other_row["node_id"]})
    assert migrated["moved"] >= 1 and migrated["target_node_id"] == other_row["node_id"]
    moved = c.resolve()
    assert moved["node_id"] == other_row["node_id"] and moved["endpoint"] == endpoint
    assert c.call(other, "GET", path, moved["access_token"]) == data
    c.admin("POST", "nodes/" + route["node_id"] + "/resume", 204)
    print("drain, active ownership removal refusal, P2P live workspace migration and resume passed", flush=True)


if __name__ == "__main__":
    with contextlib.ExitStack() as stack:
        verify(Cluster(stack, peer_accessible=True))
