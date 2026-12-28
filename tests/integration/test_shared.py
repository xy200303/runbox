"""Managed group directories and read-only workspace paths on Linux."""
import contextlib
import io
import zipfile

from test_cluster import ADMIN, SCOPE, Cluster, eventually

GROUP = "groups/default/"
FILE = "skills/report/SKILL.md"


def publish(c):
    def ensure(name):
        result = c.admin("POST", GROUP + "shared", body={"action": "ensure_dir", "paths": [name]})
        assert result["results"] == [{"path": name}]

    ensure("builtin/report")
    ensure("builtin/report")
    c.admin("PUT", GROUP + "shared/file?path=builtin/report/SKILL.md", 204, b"shared")
    c.admin("PUT", GROUP + "shared/file?path=builtin/secret.txt", 204, b"not published")
    rule = dict(source="builtin", target="skills", mode="children")
    c.admin("PUT", GROUP + "mounts", 400, dict(rule, readonly=False))
    c.admin("PUT", GROUP + "mounts", 204, rule)
    assert c.admin("GET", GROUP + "mounts")["mounts"] == [dict(rule, readonly=True)]
    c.admin("PUT", GROUP + "mounts", 409, dict(rule, target="skills/report"))
    c.admin("POST", GROUP + "shared", 409, {"action": "delete", "paths": ["builtin"]})


def exercise(c, owner, token, headers=None):
    def call(method, path, expected=200, body=None):
        return c.call(owner, method, "/v1/" + path, token, expected, body, headers)

    url = "path?path=" + FILE
    eventually(lambda: call("GET", url, (200, 404, 503)) == b"shared")
    call("GET", "path?path=skills/secret.txt", 404)
    call("PUT", url, 403, b"override")
    result = call("POST", "exec", body={"command": (
        "set -e; test \"$(cat skills/report/SKILL.md)\" = shared; "
        "if echo bad > skills/report/SKILL.md; then exit 2; fi; "
        "if rm -f skills/report; then exit 3; fi; "
        "if mv skills skills2; then exit 4; fi; "
        "mkdir -p skills/local; echo ok > skills/local/test"
    )})
    assert result["exit_code"] == 0, result
    assert call("GET", "path?path=skills/local/test") == b"ok\n"
    assert call("GET", url) == b"shared"
    listing = call("GET", "list?path=skills")
    entries = {row["name"]: row for row in listing["entries"]}
    assert entries["report"]["readonly"] and entries["report"]["is_dir"]
    assert not entries["local"].get("readonly")
    c.admin("PUT", GROUP + "shared/file?path=builtin/report/SKILL.md", 204, b"updated")
    eventually(lambda: call("GET", url, (200, 503)) == b"updated")
    c.admin("DELETE", GROUP + "mounts?target=skills", 204)

    def removed():
        out = call("POST", "exec", (200, 503), {"command": "test ! -L skills/report && test -f skills/local/test"})
        return out.get("exit_code") == 0
    eventually(removed)
    call("PUT", url, 201, b"private")
    publish(c)
    def conflict():
        data = call("GET", url, (200, 409, 503))
        return isinstance(data, dict) and data.get("code") == "mount_conflict"
    eventually(conflict)
    c.admin("DELETE", GROUP + "mounts?target=skills", 204)
    eventually(lambda: call("GET", url, (200, 409, 503)) == b"private")


def scoped_group(c):
    c.admin("POST", "groups", 201, {"name": "uni-agent"})
    def issue(role):
        return c.admin("POST", "tokens", 201, {"role": role, "groups": ["uni-agent"]})["token"]
    manager = issue("group_admin")
    user = issue("group_runner")
    base = "/admin/v1/groups/uni-agent/"
    c.call("admin", "PUT", base + "shared/file?path=assets/hello.txt", manager, 204, b"hello")
    c.call("admin", "PUT", base + "mounts", manager, 204, {"source": "assets", "target": "templates"})
    c.call("admin", "GET", "/admin/v1/groups/default/shared", manager, 403)
    c.admin("DELETE", "groups/uni-agent", 409)
    path = "/v1/path?path=templates/hello.txt"
    for ns in ("north", "south"):
        headers = {**SCOPE, "X-Runbox-Namespace": ns, "X-Runbox-Group": "uni-agent"}
        assert c.call("local", "GET", path, user, headers=headers) == b"hello"
        c.call("local", "PUT", path, user, 403, b"override", headers)
        result = c.call("local", "POST", "/v1/exec", user, body={"command": "cat templates/hello.txt"}, headers=headers)
        assert result["stdout"] == "hello", result
    c.call("local", "GET", path, ADMIN, 404, headers=SCOPE)
    c.call("admin", "PUT", base + "shared/text?path=assets/hello.txt", manager, 204, {"content": "revision"})
    assert c.call("local", "GET", path, user, headers=headers) == b"revision"
    c.stop("local")
    c.start_local()
    assert c.call("local", "GET", path, user, headers=headers) == b"revision"
    keys = c.admin("GET", "identities?group=uni-agent")["identities"]
    assert len(keys) == 2
    files = "identities/" + keys[0]["identity_hash"] + "/files"
    assert c.admin("GET", files + "?path=templates")["readonly"]
    c.admin("POST", files, 403, {"action": "delete", "paths": ["templates"]})
    copy = c.admin("POST", files, 200, {"action": "copy", "paths": ["templates/hello.txt"], "destination": "out"})
    assert copy["results"] == [{"path": "templates/hello.txt"}], copy


def standalone(c):
    c.start_local()
    for role, scope, expected in (
        ("group_admin", {}, 200),
        ("group_admin", {"namespaces": ["acme"]}, 403),
        ("group_runner", {}, 403),
        ("group_viewer", {}, 403),
    ):
        token = c.admin("POST", "tokens", 201, {"role": role, "groups": ["default"], **scope})["token"]
        c.call("admin", "GET", "/admin/v1/" + GROUP + "mounts", token, expected)
        c.call("admin", "GET", "/admin/v1/groups/other/shared", token, 403)
    publish(c)
    exercise(c, "local", ADMIN, SCOPE)
    scoped_group(c)
    for filename, status in (("../escape", 400), ("good/document.tex", 200)):
        archive = io.BytesIO()
        with zipfile.ZipFile(archive, "w") as z:
            z.writestr(filename, "source")
        c.admin("PUT", GROUP + "shared/file?path=test.zip", 204, archive.getvalue())
        c.admin("POST", GROUP + "shared", status, {"action": "extract", "paths": ["test.zip"], "destination": "templates"})
    c.admin("PUT", GROUP + "mounts", 204, {"source": "templates", "target": "tex"})
    assert c.call("local", "GET", "/v1/path?path=tex/good/document.tex", ADMIN, headers=SCOPE) == b"source"
    c.stop("local")


def cluster(c):
    c.start("controller")
    publish(c)
    join = c.reveal_join_token()
    for name in ("alpha", "beta"):
        c.start(name, join=join)
        row = eventually(lambda: next((r for r in c.workers() if r["endpoint"] == c.url(name)), None))
        if row["status"] == "pending":
            c.admin("POST", "nodes/" + row["node_id"] + "/approve", 204)
        eventually(lambda: all(r["status"] == "ready" for r in c.workers()))
        c.call("controller", "GET", "/cluster/v1/nodes/" + row["node_id"] + "/shared", ADMIN, 401)
    first = c.resolve()
    owner = next(n for n in ("alpha", "beta") if c.url(n) == first["endpoint"])
    second = c.resolve("bob")
    other = "beta" if owner == "alpha" else "alpha"
    assert second["endpoint"] == c.url(other)
    url = "/v1/path?path=" + FILE
    eventually(lambda: c.call(other, "GET", url, second["access_token"], (200, 503, 404)) == b"shared")
    exercise(c, owner, first["access_token"])
    def unmounted():
        data = c.call(other, "GET", url, second["access_token"], (200, 404, 503))
        return isinstance(data, dict) and data.get("code") == "not_found"
    eventually(unmounted)


if __name__ == "__main__":
    with contextlib.ExitStack() as stack:
        standalone(Cluster(stack))
    with contextlib.ExitStack() as stack:
        cluster(Cluster(stack))
    print("shared directory checks passed")
