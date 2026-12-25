"""Live policy inheritance with temporary databases, credentials and private volumes."""
import contextlib
import hashlib
import json

from test_cluster import ADMIN, BUSINESS, Cluster, eventually


def check(c, clustered):
    role = "cluster" if clustered else "standalone"
    if clustered:
        c.start("controller")
        c.admin("PATCH", "cluster/join", body={"approval": "auto"})
        c.start("alpha")
        c.start("beta")
        eventually(lambda: len(c.workers()) == 2 and all(n["status"] == "ready" for n in c.workers()))
    else:
        c.start_local()

    def sync():
        if clustered:
            eventually(lambda: all(not n["policy_pending"] and not n["policy_failed"] for n in c.workers()))

    def identity(ns, username="alice"):
        headers = {"X-Runbox-Identity": username}
        if ns:
            headers["X-Runbox-Namespace"] = ns
        if clustered:
            grant = c.call("controller", "POST", "/v1/routes/resolve", BUSINESS, headers=headers)
            host = next(k for k in ("alpha", "beta") if c.url(k) == grant["endpoint"])
            token, headers = grant["access_token"], {}
        else:
            host, token = "local", BUSINESS

        def api(method, path, expected=200, body=None):
            return c.call(host, method, "/v1/" + path, token, expected, body, headers)
        raw = (ns + "\x00" if ns else "") + username
        key = hashlib.sha256(raw.encode()).hexdigest()
        return api, "identities/" + key + "/policy", host

    default, tenant = "policies/default", "namespaces/acme/policy"
    a, policy_a, owner = identity("acme")
    a2, _, other_worker = identity("acme", "bob")
    b, policy_b, _ = identity("other")
    solo, policy_solo, _ = identity("")
    if clustered:
        assert owner != other_worker
    path = "path?path=limits/sample"
    for caller in (a, a2, b, solo):
        caller("PUT", path, 201, b"old")
    manager = c.admin("POST", "tokens", 201, {"purpose": "admin", "namespaces": ["acme"],
                      "permissions": ["monitor.read", "policies.write", "audit.read"]})["token"]
    c.redactions.add(manager)

    def scoped(method, target, expected=200, body=None):
        return c.call("admin", method, "/admin/v1/" + target, manager, expected, body)

    for target, status in ((default, 403), ("namespaces/other/policy", 403), (policy_b, 404), (policy_solo, 404)):
        scoped("GET", target, status)
        scoped("PATCH", target, status, {"max_upload_bytes": 1})
    c.admin("PATCH", default, 400, {"invalid": 12})
    c.admin("PATCH", default, 400, {"max_timeout_seconds": -1})
    info = c.admin("GET", default)
    assert not info["kernel_available"]
    c.admin("PATCH", default, 409, {"memory_max_bytes": 1 << 25, "max_upload_bytes": 1})
    assert c.admin("GET", default)["overrides"] == {}
    print(role, "scope enforcement and unsupported kernel policy rejection passed", flush=True)

    c.admin("PATCH", default, body={"max_upload_bytes": 14})
    scoped("PATCH", tenant, body={"max_identity_concurrency": 1, "max_upload_bytes": 4,
                                   "max_stdout_bytes": 1024, "max_timeout_seconds": 1})
    scoped("PATCH", policy_a, body={"max_upload_bytes": 8, "max_identity_concurrency": 0})
    sync()
    state = scoped("GET", policy_a)
    assert state["sources"]["max_timeout_seconds"] == "namespace"
    assert state["sources"]["max_upload_bytes"] == "identity"
    assert state["effective"]["max_identity_concurrency"] == 0
    for target in (policy_b, policy_solo):
        assert c.admin("GET", target)["effective"]["max_upload_bytes"] == 14
    a("PUT", path, 200, b"12345678")
    a("PUT", path, 413, b"123456789")
    assert a("GET", path) == b"12345678"
    a2("PUT", path, 413, b"12345")
    assert a2("GET", path) == b"old"
    for caller in (b, solo):
        caller("PUT", path, 200, b"123456789")
        caller("PUT", path, 413, b"x" * 15)
    result = a("POST", "exec", body={"command": "printf '%02048d' 0", "skip_outputs": True})
    assert result["stdout"] == "0" * 512 + "\n…(1024 bytes truncated)…\n" + "0" * 512
    a("POST", "exec", 409, {"command": "sleep 5", "timeout_seconds": 5, "skip_outputs": True})
    print(role, "global, namespace and identity upload limits, atomic rejection, stdout and timeout passed", flush=True)

    scoped("PATCH", tenant, body={"max_timeout_seconds": None})
    sync()
    j1 = a("POST", "jobs", (200, 201, 202), {"command": "sleep 20"})
    j2 = a2("POST", "jobs", (200, 201, 202), {"command": "sleep 20"})
    assert a("GET", path) == b"12345678"
    assert a2("GET", path, 409)["code"] == "busy"
    assert b("GET", path) == b"123456789"
    scoped("PATCH", tenant, body={"max_identity_concurrency": 0})
    sync()
    assert a2("GET", path) == b"old"
    for caller, job in ((a, j1), (a2, j2)):
        assert caller("DELETE", "jobs/" + job["id"])["status"] == "canceled"
    scoped("PATCH", policy_a, body={"max_upload_bytes": None})
    sync()
    assert scoped("GET", policy_a)["effective"]["max_upload_bytes"] == 4
    a("PUT", path, 413, b"abcde")
    events = [e for e in scoped("GET", "audit")["events"] if e["action"] == "policy.update"]
    assert len(events) == 5 and all(e["namespaces"] == ["acme"] for e in events)
    assert manager not in json.dumps(events) and ADMIN not in json.dumps(events)
    print(role, "live admission, explicit zero, inheritance reset and scoped audit passed", flush=True)

    if clustered:
        c.stop("controller")
        c.start("controller")
        c.stop(owner)
        c.start(owner, join=None)
        # The prior process can still have a live heartbeat in Redis. Require
        # readiness from this new process as well as the control-plane view.
        eventually(lambda: c.call(owner, "GET", "/ready", expected=(200, 503))["status"] == "ready")
        eventually(lambda: all(n["status"] == "ready" for n in c.workers()))
        sync()
    else:
        c.stop("local")
        c.start_local()
    a, _, _ = identity("acme")
    assert c.admin("GET", policy_a)["effective"]["max_upload_bytes"] == 4
    a("PUT", path, 413, b"abcde")
    assert a("GET", path) == b"12345678"
    print(role, "persistent limits after restart passed", flush=True)


if __name__ == "__main__":
    for cluster_mode in (False, True):
        with contextlib.ExitStack() as stack:
            check(Cluster(stack), cluster_mode)
