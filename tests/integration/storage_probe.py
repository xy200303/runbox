"""Executed via stdin inside an isolated, read-only Linux test image."""
import concurrent.futures
import contextlib
import http.client
import json
import os
from pathlib import Path
import secrets
import subprocess
import sys
import tempfile
import time
import threading

ADMIN, BUSINESS = secrets.token_hex(32), secrets.token_hex(32)
DB_PASSWORD = os.environ.pop("POSTGRES_PASSWORD", secrets.token_hex(24))


def call(method, path, expected, token=None, headers=None, data=None, identity="same-user"):
    admin = path.startswith("/admin")
    c = http.client.HTTPConnection("127.0.0.1", 8099, timeout=8)
    try:
        h = dict(headers or {})
        if token:
            h["Authorization"] = "Bearer " + token
        if not admin:
            h.update({"X-Runbox-Identity": identity, "X-Runbox-Namespace": "acme"})
        if isinstance(data, dict):
            data = json.dumps(data).encode()
            h["Content-Type"] = "application/json"
        c.request(method, path, data, h)
        response = c.getresponse()
        body = response.read()
        assert response.status == expected, (method, path, response.status, body[:120])
        return (json.loads(body) if body else None), response.getheader("Set-Cookie", "")
    finally:
        c.close()


@contextlib.contextmanager
def server(options):
    with tempfile.TemporaryFile() as logs:
        proc = subprocess.Popen(["runboxd"], env={**os.environ, **options}, stdout=logs, stderr=logs)
        try:
            for _ in range(180):
                if proc.poll() is not None:
                    logs.seek(0)
                    text = logs.read().decode()
                    assert all(item not in text for item in (ADMIN, BUSINESS, DB_PASSWORD))
                    raise RuntimeError("runner startup failed: " + text[-400:])
                try:
                    call("GET", "/ready", 200)
                    break
                except OSError:
                    time.sleep(.05)
            else:
                raise RuntimeError("runner not ready")
            yield
        finally:
            if proc.poll() is None:
                proc.terminate()
                assert proc.wait(timeout=12) == 0
            logs.seek(0)
            log = logs.read().decode()
            assert all(item not in log for item in (ADMIN, BUSINESS, DB_PASSWORD, "same-user"))


def rejected(options):
    p = subprocess.run(["runboxd"], env={**os.environ, **options}, capture_output=True, timeout=12)
    assert p.returncode != 0
    log = (p.stdout + p.stderr).decode()
    assert all(item not in log for item in (ADMIN, BUSINESS, DB_PASSWORD))


BROWSER = "https://app.example"


def issue(method, path="incoming/data", limit=64, token=None, expected=201, **options):
    if token is None:
        token = BUSINESS
    request = dict(method=method, path=path, max_bytes=limit, origin=BROWSER, ttl_seconds=30)
    result, _ = call("POST", "/v1/transfers", expected, token, data={**request, **options})
    if expected != 201:
        return None
    assert result["method"] == method and result["path"] == path and result["max_bytes"] == limit
    assert "same-user" not in json.dumps(result) and "acme" not in json.dumps(result)
    return result["token"]


def transfer(token, method="GET", path="incoming/data", payload=None, **headers):
    with contextlib.closing(http.client.HTTPConnection("127.0.0.1", 8099, timeout=8)) as c:
        h = {"Origin": BROWSER, "Content-Type": "application/octet-stream", "Authorization": "Bearer " + token}
        c.request(method, "/v1/path?path=" + path, body=payload, headers={**h, **headers})
        res = c.getresponse()
        body = res.read()
        if 200 <= res.status < 300:
            assert res.getheader("Access-Control-Allow-Origin") == BROWSER
            assert not res.getheader("Access-Control-Allow-Credentials")
        return res.status, body


def check_transfer_race():
    # Each independent upload must be permitted. Exactly one complete file wins.
    workers = 6
    tokens = [issue("PUT", limit=65536) for _ in range(workers)]
    data = [bytes([i + 65]) * 65536 for i in range(workers)]
    barrier = threading.Barrier(workers, timeout=6)
    def write(i):
        barrier.wait()
        return transfer(tokens[i], "PUT", payload=data[i])
    with concurrent.futures.ThreadPoolExecutor(workers) as pool:
        writes = list(pool.map(write, range(workers)))
        failures = [(s, body[:120]) for s, body in writes if s not in (200, 201)]
        assert not failures, failures
        shared = issue("GET", limit=65536)
        def read(_):
            barrier.wait()
            return transfer(shared)
        replies = list(pool.map(read, range(workers)))
        assert sorted(code for code, _ in replies) == [200] + [401] * (workers - 1)
        assert next(body for code, body in replies if code == 200) in data


def check_transfers():
    for invalid in ("../escape", "/tmp/test", "a//b"):
        issue("PUT", invalid, expected=400)
    for bad in ("http://app.example", "https://*", "https://app.example/", "https://a@b"):
        issue("PUT", origin=bad, expected=400)
    issue("DELETE", expected=400)
    issue("GET", ttl_seconds=301, expected=400)
    issue("PUT", limit=-1, expected=400)
    admin_only, _ = call("POST", "/admin/v1/tokens", 201, ADMIN,
                         data={"purpose": "admin", "permissions": ["settings.read"]})
    issue("PUT", token=admin_only["token"], expected=403)
    with contextlib.closing(http.client.HTTPConnection("127.0.0.1", 8099, timeout=8)) as c:
        c.request("OPTIONS", "/v1/path?path=incoming/data",
                  headers={"Origin": BROWSER, "Access-Control-Request-Method": "PUT"})
        response = c.getresponse()
        assert response.status == 204 and response.getheader("Access-Control-Allow-Origin") == BROWSER
    check_transfer_race()
    assert transfer(issue("PUT", limit=2), "PUT", payload=b"long")[0] == 413
    assert transfer(issue("PUT", limit=2), "PUT", payload=iter([b"la", b"rge"]))[0] == 413
    code, content = transfer(issue("GET", limit=65536))
    assert code == 200 and len(content) == 65536 and len(set(content)) == 1
    assert transfer(issue("GET", limit=1))[0] == 413
    assert transfer(issue("GET", limit=65536), Range="bytes=0-3")[0] == 206
    assert transfer(issue("GET"), Range="bytes=0-3,1-5")[0] == 403
    assert transfer(issue("GET"), "PUT", payload=b"x")[0] == 403
    assert transfer(issue("GET"), path="other")[0] == 403
    assert transfer(issue("GET"), Origin="https://bad.example")[0] == 403
    assert transfer(issue("GET"), **{"X-Runbox-Identity": "override"})[0] == 403
    assert transfer(issue("GET"), **{"X-Runbox-Namespace": "other"})[0] == 403
    cmd = "ln incoming/data incoming/alias && test $(stat -c %u incoming/data) = $(id -u)"
    out, _ = call("POST", "/v1/exec", 200, BUSINESS, data={"command": cmd})
    assert out["exit_code"] == 0
    assert transfer(issue("GET", limit=65536))[0] == 403
    assert transfer(issue("PUT"), "PUT", payload=b"x")[0] == 403
    call("POST", "/v1/exec", 401, issue("PUT"), data={"command": "true"})
    cred, _ = call("POST", "/admin/v1/tokens", 201, ADMIN,
                   data={"purpose": "business", "permissions": ["files.read"], "namespaces": ["acme"]})
    issue("PUT", token=cred["token"], expected=403)
    one = issue("GET", token=cred["token"])
    call("DELETE", "/admin/v1/tokens/" + cred["id"], 204, ADMIN)
    assert transfer(one)[0] == 401


def check_monitor():
    def manager(ns, stop):
        perms = ["monitor.read"] + (["tasks.stop"] if stop else [])
        cred, _ = call("POST", "/admin/v1/tokens", 201, ADMIN,
                       data={"purpose": "admin", "permissions": perms, "namespaces": [ns]})
        return cred["token"]
    readonly = manager("acme", False)
    foreign = manager("other", True)
    operator = manager("acme", True)
    job, _ = call("POST", "/v1/jobs", 202, BUSINESS, data={"command": "echo private-payload; sleep 30"})
    stop = "/admin/v1/tasks/" + job["id"] + "/stop"
    call("POST", stop, 403, readonly)
    call("POST", stop, 404, foreign)
    for name in ("tasks", "identities", "namespaces"):
        path = "/admin/v1/" + name
        empty, _ = call("GET", path, 200, foreign)
        assert empty[name] == []
        data, _ = call("GET", path, 200, readonly)
        assert len(data[name]) == 1 and data[name][0]["namespace"] == "acme"
        assert not any(x in json.dumps(data) for x in ("private-payload", "same-user", "uid"))
        call("GET", path + "?namespace=other", 403, readonly)
        call("GET", path + "?namespace=", 403, readonly)
        call("GET", path + "?namespace=acme&namespace=other", 400, ADMIN)
    scope, _ = call("GET", "/admin/v1/overview", 200, readonly)
    assert scope["running"] == scope["active_identities"] == scope["running_jobs"] == 1
    assert "node" not in scope
    other, _ = call("GET", "/admin/v1/overview", 200, foreign)
    assert other["running"] == other["running_jobs"] == 0 and "node" not in other
    full, _ = call("GET", "/admin/v1/overview", 200, ADMIN)
    assert full["node"]["volume"]["available"]
    with contextlib.closing(http.client.HTTPConnection("127.0.0.1", 8099, timeout=8)) as c:
        c.request("GET", "/admin/v1/events", headers={"Authorization": "Bearer " + readonly})
        resp = c.getresponse()
        assert resp.status == 200 and resp.readline().strip() == b"event: overview"
        assert json.loads(resp.readline().removeprefix(b"data: "))["running_jobs"] == 1
        resp.close()
    stopped, _ = call("POST", stop, 200, operator)
    assert stopped["status"] == "canceled"
    audit, _ = call("GET", "/admin/v1/audit", 200, ADMIN)
    assert audit["events"][0]["action"] == "task.stop.request"
    assert "private-payload" not in json.dumps(audit)


def check(db, cache, root):
    global BUSINESS
    opts = dict(RUNBOX_ADMIN_ENABLED="true", RUNBOX_TOKEN=ADMIN, RUNBOX_POOL_ENABLED="false",
                RUNBOX_ADDR="127.0.0.1:8099", RUNBOX_ROOT=root, RUNBOX_DB_DRIVER=db, RUNBOX_CACHE_DRIVER=cache)
    if db == "postgres":
        opts["RUNBOX_DB_DSN"] = "postgres://postgres:" + DB_PASSWORD + "@db:5432/runbox_" + cache + "?sslmode=disable"
    if cache == "redis":
        opts["RUNBOX_REDIS_URL"] = "redis://cache:6379/1"
    origin = {"Origin": "http://127.0.0.1:8099"}
    settings, session = "/admin/v1/settings", "/admin/v1/session"
    with server(opts):
        biz_cred, _ = call("POST", "/admin/v1/tokens", 201, ADMIN,
                           data={"purpose": "business", "permissions": ["execute", "files.read", "files.write", "workspace.delete"], "namespaces": ["acme"]})
        BUSINESS = biz_cred["token"]
        call("POST", session, 403, ADMIN, {"Origin": "https://unrelated.example"})
        call("POST", session, 403, BUSINESS, origin)
        result, cookie = call("POST", session, 200, ADMIN, origin)
        assert "HttpOnly" in cookie and "SameSite=Strict" in cookie
        assert ADMIN not in cookie and ADMIN not in json.dumps(result)
        headers = dict(origin, Cookie=cookie.split(";")[0])
        call("GET", settings, 200, headers=headers)
        call("PATCH", settings, 403, headers=headers, data={"max_queue": 2})
        headers["X-CSRF-Token"] = result["csrf_token"]
        call("PATCH", settings, 403, headers=dict(headers, Origin="https://other.example"), data={"max_queue": 2})
        call("PATCH", settings, 200, headers=headers, data={"max_queue": 2})
        cmd = "test -z \"$RUNBOX_DB_DSN$RUNBOX_REDIS_URL$RUNBOX_TOKEN$RUNBOX_ADMIN_TOKEN\" && echo ok > kept && id -u"
        out, _ = call("POST", "/v1/exec", 200, BUSINESS, data={"command": cmd})
        assert out["exit_code"] == 0 and int(out["stdout"]) > 0
        uid = out["stdout"]
        current, _ = call("GET", settings, 200, ADMIN)
        assert current["volume"]["available"] and not current["volume"]["allocation_blocked"]
        assert current["volume"]["inodes_total"] > 0
        threshold = current["volume"]["bytes_total"] + 1
        blocked, _ = call("PATCH", settings, 200, ADMIN, data={"min_free_bytes": threshold})
        assert blocked["volume"]["reason"] == "low_disk_space"
        denied, _ = call("POST", "/v1/exec", 503, BUSINESS, data={"command": "false"}, identity="fresh")
        assert denied["code"] == "low_disk_space"
        check_transfers()
        check_monitor()
        hold, _ = call("PATCH", settings, 200, ADMIN, data={
            "min_free_bytes": None, "min_free_inodes": current["volume"]["inodes_total"] + 1})
        assert hold["volume"]["reason"] == "low_inodes"
        assert hold["effective"]["allocation_rejected"] == 1
    assert (Path(root) / "state/runbox.db").exists() == (db == "sqlite")
    with server(opts):
        current, _ = call("GET", settings, 200, ADMIN)
        assert current["effective"]["max_queue"] == 2
        assert current["volume"]["reason"] == "low_inodes"
        call("POST", "/v1/exec", 503, BUSINESS, data={"command": "false"}, identity="fresh")
        cleared, _ = call("PATCH", settings, 200, ADMIN, data={"min_free_inodes": 0})
        assert not cleared["volume"]["allocation_blocked"]
        out, _ = call("POST", "/v1/exec", 200, BUSINESS, data={"command": "id -u"}, identity="fresh")
        assert out["stdout"] != uid
        call("DELETE", "/v1/workspace", 200, BUSINESS, identity="fresh")
        out, _ = call("POST", "/v1/exec", 200, BUSINESS, data={"command": "cat kept; id -u"})
        assert out["stdout"] == "ok\n" + uid
        call("GET", session, 200 if cache == "redis" else 401, headers=headers)
        login, cookie = call("POST", session, 200, ADMIN, origin)
        h = dict(origin, Cookie=cookie.split(";")[0])
        h["X-CSRF-Token"] = login["csrf_token"]
        call("DELETE", session, 204, headers=h)
        call("GET", session, 401, headers=h)
        admin_session_tok, _ = call("POST", "/admin/v1/tokens", 201, ADMIN,
                                    data={"purpose": "admin", "permissions": ["settings.read", "tokens.read"]})
        login, cookie = call("POST", session, 200, admin_session_tok["token"], origin)
        call("POST", "/admin/v1/tokens/" + login["token_id"] + "/rotate", 200, ADMIN)
        call("GET", settings, 401, headers=dict(origin, Cookie=cookie.split(";")[0]))
        if cache == "redis":
            call("GET", session, 200, headers=headers)
    if db == "postgres":
        with tempfile.TemporaryDirectory() as wrong:
            rejected(dict(opts, RUNBOX_ROOT=wrong))
            assert not (Path(wrong) / ".runbox-volume").exists()
        rejected(dict(opts, RUNBOX_DB_DSN=opts["RUNBOX_DB_DSN"].replace("db:5432", "db:1")))
        assert not (Path(root) / "state/runbox.db").exists()
    if cache == "redis":
        rejected(dict(opts, RUNBOX_REDIS_URL="redis://cache:1/1"))
    print(db, cache, "passed")


if sys.argv[1:] == ["--stress"]:
    with tempfile.TemporaryDirectory() as root:
        options = dict(RUNBOX_ADMIN_ENABLED="true", RUNBOX_TOKEN=ADMIN, RUNBOX_POOL_ENABLED="false",
                       RUNBOX_ADDR="127.0.0.1:8099", RUNBOX_ROOT=root)
        BUSINESS = ADMIN
        with server(options):
            for _ in range(100):
                check_transfer_race()
            print("100 rounds, 600 writes, 100 reads, 500 rejected replays, all files intact")
else:
    for driver in ("sqlite", "postgres"):
        for kind in ("memory", "redis"):
            with tempfile.TemporaryDirectory() as root:
                check(driver, kind, root)
