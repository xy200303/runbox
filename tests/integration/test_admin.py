"""Browser acceptance checks against isolated Linux services. No production data."""
import contextlib
import json
import os
import secrets
import shlex
import subprocess
import sys
from pathlib import Path

from test_cluster import Cluster, ADMIN, BUSINESS, SCOPE, IMAGE, unused_port, eventually


def browser(c, role, join_token="unused", file_reader=""):
    env = dict(os.environ, RUNBOX_TEST_ADMIN_URL=c.url("admin"), RUNBOX_TEST_ADMIN_TOKEN=ADMIN,
               RUNBOX_TEST_JOIN=join_token, RUNBOX_TEST_ROLE=role, RUNBOX_TEST_FILE_READER=file_reader)
    observer = c.admin("POST", "tokens", 201, {"purpose": "admin", "permissions": ["settings.read"]})
    env["RUNBOX_TEST_READONLY"] = observer["token"]
    if role == "controller":
        tenant = c.admin("POST", "tokens", 201, {"purpose": "admin", "permissions": ["monitor.read"],
                                                "namespaces": ["acme"]})
        c.redactions.add(tenant["token"])
        env.update(RUNBOX_TEST_CONTAINER=c.services["command"], RUNBOX_TEST_ENDPOINT=c.url("command"),
                   RUNBOX_TEST_TENANT=tenant["token"], RUNBOX_TEST_FILE_NODE=c.url("one"))
    exe = Path("C:/Program Files/Google/Chrome/Application/chrome.exe")
    if sys.platform == "win32" and exe.exists():
        env.setdefault("RUNBOX_CHROME", str(exe))
    subprocess.run(["node", "admin/test/browser.mjs"], env=env, check=True, timeout=135)


def check_insights(c, node, token, headers=None):
    c.call(node, "POST", "/v1/exec", token, body={
        "command": "mkdir -p samples/nested && echo private-output > samples/nested/readme.txt "
                   "&& ln -s / samples/link && echo test > samples/original && ln samples/original samples/copy "
                   "&& head -c 10 /dev/zero > samples/data.bin && truncate -s 1048577 samples/large "
                   "&& printf 'from pathlib import Path\\n\\n\\ndef list_files(folder: Path):\\n"
                   "    for path in sorted(folder.iterdir()):\\n        if path.is_file():\\n"
                   "            print(path.name, path.stat().st_size)\\n\\n\\n"
                   "if __name__ == \"__main__\":\\n    list_files(Path.cwd())\\n' > samples/nested/example.py"
    }, headers=headers)
    c.call(node, "POST", "/v1/exec", token, body={"command": "exit 7"}, headers=headers)
    stats = c.admin("GET", "insights?window=1h&namespace=acme")
    assert stats["completed"] == 2 and stats["failed"] == 1 and len(stats["intervals"]) == 12, stats
    assert not stats.get("machines") and "private-output" not in json.dumps(stats)
    assert stats["failures"][0]["exit_code"] == 7 and stats["executing_workspaces"] == 1
    key = stats["recent"][0]["identity_hash"]
    path = f"identities/{key}/files"
    assert {f["name"] for f in c.admin("GET", path + "?path=samples/nested")["entries"]} == {"readme.txt", "example.py"}
    c.admin("GET", path + "?path=../", 400)
    c.admin("GET", path + "?path=samples/link/etc", (400, 403, 404))
    c.admin("GET", path + "?namespace=other", 404)
    c.admin("GET", path + "?path=x&path=y", 400)
    c.admin("GET", "insights?window=year", 400)
    observer = c.admin("POST", "tokens", 201, {"purpose": "admin", "permissions": ["monitor.read"],
                                              "namespaces": ["acme"]})
    c.call("admin", "GET", "/admin/v1/" + path, observer["token"], 403)
    text = f"identities/{key}/text?path="
    file = text + "samples/nested/readme.txt"
    assert c.admin("GET", file) == {"content": "private-output\n"}
    c.call("admin", "GET", "/admin/v1/" + file, observer["token"], 403)
    c.call("admin", "PUT", "/admin/v1/" + file, observer["token"], 403, {"content": "blocked"})
    reader = c.admin("POST", "tokens", 201, {"role": "group_admin", "groups": ["default"],
                                            "namespaces": ["acme"]})["token"]
    assert c.call("admin", "GET", "/admin/v1/" + file, reader)["content"] == "private-output\n"
    c.call("admin", "PUT", "/admin/v1/" + file, reader, 204, {"content": "private-output\n"})
    c.admin("PUT", file + "&namespace=other", 404, {"content": "wrong scope"})
    c.admin("GET", text + "samples/link/etc/passwd", (400, 403, 404))
    c.admin("GET", text + "samples/copy", 403)
    c.admin("GET", text + "samples/large", 413)
    c.admin("PUT", text + "missing", 404, {"content": "do not create"})
    c.admin("PUT", text + "samples/data.bin", 415, {"content": "do not replace binary"})
    c.admin("PUT", file, 400, {})
    c.admin("PUT", file, 415, {"content": "bad\x00text"})
    c.admin("PUT", file, 413, {"content": "X" * 1048577})
    assert c.admin("GET", file)["content"] == "private-output\n"
    for value in ("", "Runbox 工作区\n\n在这里查看文件，也可以修改后保存。\n"):
        c.admin("PUT", file, 204, {"content": value})
        assert c.admin("GET", file)["content"] == value
    check_manager(c, key, observer["token"], node, token)
    audit = json.dumps(c.admin("GET", "audit"))
    assert "workspace.write" in audit and "readme.txt" not in audit and "private-output" not in audit
    print(node, "execution history, directory, read/write, scopes and audit checks passed", flush=True)


def check_manager(c, key, observer, node, token):
    url = f"identities/{key}/files"
    signing = f"/admin/v1/identities/{key}/transfers"
    target = "admin" if node == "local" else node
    origin = {"Origin": c.url("admin")}

    def sign(method, path, headers=None):
        grant = c.call("admin", "POST", signing, ADMIN, 201, {"method": method, "path": path}, headers)
        assert grant["expires_at"]
        if target == "admin":
            assert grant["url"].startswith("/admin/v1/path?")
            return grant["url"]
        assert grant["url"].startswith(c.url(node) + "/v1/path?")
        return grant["url"].removeprefix(c.url(node))

    def download(path, status=200, headers=None):
        return c.call(target, "GET", sign("GET", path), expected=status, headers=headers)

    def apply(action, paths, **options):
        result = c.admin("POST", url, 200, dict(action=action, paths=paths, **options))["results"]
        assert [item["path"] for item in result] == paths
        return [item.get("error") for item in result]

    operation = {"action": "delete", "paths": ["samples"]}
    c.call("admin", "POST", "/admin/v1/" + url, observer, 403, operation)
    c.admin("POST", url + "?namespace=wrong", 404, operation)
    for rel in ("", ".", "..", "../outside", "/tmp", "samples/../../a"):
        c.admin("POST", url, 400, {"action": "delete", "paths": [rel]})
    c.admin("POST", url, 400, {"action": "copy", "paths": ["samples"], "destination": "samples/nested"})
    c.admin("POST", url, 400, {"action": "rename", "paths": ["samples"], "destination": "../escape"})
    assert apply("mkdir", ["staging"]) == [None]
    binary = "staging/document.bin"
    c.call("admin", "POST", signing, observer, 403, {"method": "GET", "path": binary})
    c.call("admin", "POST", signing, ADMIN, 400, {"method": "DELETE", "path": binary})
    c.call("admin", "POST", signing, ADMIN, 400, {"method": "GET", "path": "../outside"})
    c.call("admin", "POST", signing + "?namespace=wrong", ADMIN, 404, {"method": "GET", "path": binary})
    before = c.metrics(node, token)
    payload = bytes(range(256)) * 8193
    upload = sign("PUT", binary, origin)
    if target != "admin":
        c.call(target, "OPTIONS", upload, expected=204, headers={**origin, "Access-Control-Request-Method": "PUT"})
    c.call(target, "PUT", upload, None, 201, payload, origin)
    c.call(target, "PUT", upload, None, 401, b"replay", origin)
    stream = sign("GET", binary)
    assert c.call(target, "GET", stream) == payload
    c.call(target, "GET", stream, expected=401)
    assert download(binary, 206, {"Range": "bytes=253-258"}) == payload[253:259]
    after = c.metrics(node, token)
    assert after["runbox_upload_bytes_total"] - before["runbox_upload_bytes_total"] == len(payload)
    assert after["runbox_download_bytes_total"] - before["runbox_download_bytes_total"] == len(payload) + 6
    if node != "local":
        counts = c.metrics("controller", BUSINESS)
        assert counts["runbox_upload_bytes_total"] == counts["runbox_download_bytes_total"] == 0
    else:
        pending = sign("PUT", "staging/policy")
        policy = f"identities/{key}/policy"
        c.admin("PATCH", policy, body={"max_upload_bytes": 4})
        try:
            c.call(target, "PUT", pending, None, 413, b"12345")
            c.call(target, "PUT", sign("PUT", "staging/policy"), None, 413, iter([b"123", b"45"]))
            download("staging/policy", 404)
            c.call(target, "PUT", sign("PUT", "staging/policy"), None, 201, iter([b"12", b"34"]))
        finally:
            c.admin("PATCH", policy, body={"max_upload_bytes": None})
    c.call(target, "PUT", sign("PUT", binary), None, 409, b"conflict")
    assert apply("create", [binary]) == ["exists"]
    assert download(binary) == payload
    assert apply("rename", ["staging/document.bin"], destination="renamed") == [None]
    assert apply("copy", ["samples/nested", "samples/link"], destination="staging") == [None, "bad_request"]
    assert apply("copy", ["staging"], destination="samples") == [None]
    assert apply("move", ["staging/nested", "staging/renamed"], destination="samples") == ["exists", None]
    assert apply("delete", ["staging", "missing"]) == [None, "not_found"]
    assert apply("delete", ["samples/staging", "samples/renamed"]) == [None, None]
    assert len(download("samples/large")) == 1048577
    download("samples/link/etc/passwd", (400, 403, 404))
    download("samples/copy", (400, 403, 404))
    print("Multi-file actions, destination conflicts, binary uploads and downloads passed", flush=True)


def standalone(c):
    file_reader = secrets.token_hex(32)
    c.start_local(file_reader)
    check_insights(c, "local", BUSINESS, SCOPE)
    c.call("local", "GET", "/", expected=404)
    c.call("local", "POST", "/v1/jobs", BUSINESS, (200, 201, 202), {"command": "sleep 100"}, SCOPE)
    key = c.admin("GET", "identities")["identities"][0]["identity_hash"]
    url = f"/admin/v1/identities/{key}/text?path=samples/nested/example.py&group=default&namespace=acme"
    assert "def" in c.call("admin", "GET", url, file_reader)["content"]
    c.call("admin", "PUT", url, file_reader, 403, {"content": "blocked"})
    c.call("admin", "POST", f"/admin/v1/identities/{key}/files", file_reader, 403,
           {"action": "delete", "paths": ["samples"]})
    signing = f"/admin/v1/identities/{key}/transfers"
    c.call("admin", "POST", signing, file_reader, 403, {"method": "PUT", "path": "bad"})
    link = c.call("admin", "POST", signing, file_reader, 201, {"method": "GET", "path": "samples/large"})
    assert len(c.call("admin", "GET", link["url"])) == 1048577
    browser(c, "standalone", file_reader=file_reader)
    assert c.admin("GET", "settings")["effective"]["max_queue"] == 0
    assert c.admin("GET", "tasks")["tasks"][0]["status"] == "canceled"
    c.stop("local")


def join_variants(c, token):
    """Exercise the other three command forms after the browser's native join."""
    c.redactions.add(token)
    config = c.admin("GET", "cluster/join")
    render = """
    import { command } from './admin/src/features/cluster/join.ts'
    const { controller, options, token } = JSON.parse(process.env.TEST_RENDER)
    process.stdout.write(command(controller, '0.6.0', options, token))
    """
    tls = dict(SSL_CERT_FILE="/tls/cert", RUNBOX_TLS_CERT="/tls/cert", RUNBOX_TLS_KEY="/tls/key", RUNBOX_POOL_ENABLED="false")
    for mode, inject in (("docker", False), ("docker", True), ("native", True)):
        name = mode + ("-env" if inject else "-inline")
        port = c.ports[name] = unused_port()
        opts = dict(name=c.network + "-" + name, mode=mode, endpoint="" if inject else c.url(name),
                    image="full", port=port, memory=384, cpus=1, pids=160)
        request = dict(controller=config["controller_url"], options=opts)
        if not inject:
            request["token"] = token
        command = subprocess.check_output(["node", "--input-type=module", "-e", render], text=True,
                                          env=dict(os.environ, TEST_RENDER=json.dumps(request)))
        assert (token in command) == (not inject) and ADMIN not in command and BUSINESS not in command
        injected = dict(RUNBOX_JOIN_TOKEN=token, RUNBOX_ADVERTISE_URL=c.url(name)) if inject else {}
        if mode == "docker":
            # Parse the POSIX assignment without passing a credential on a host
            # command line. Preserve the generated flags, port and named volume.
            argv = shlex.split(command.replace("\\\n", ""))
            if not inject:
                assert argv[0] == "RUNBOX_JOIN_TOKEN=" + token
                injected["RUNBOX_JOIN_TOKEN"] = argv.pop(0).split("=", 1)[1]
            assert argv[:5] == ["docker", "run", "-d", "--name", opts["name"]]
            assert argv[-2:] == ["xy200303/runbox:v0.6.0", "--role=worker"]
            assert c.volume(name + "-data") + ":/workspace" in argv
            assert "RUNBOX_JOIN_TOKEN" in argv and token not in " ".join(argv)
            # The release tag does not exist yet. Use the test binary and
            # supply only the private test network and TLS fixture.
            c.run(name, tls, "-v", c.tls + ":/tls:ro", *argv[3:-2], IMAGE, argv[-1], host_env=injected)
        else:
            assert "RUNBOX_JOIN_TOKEN" not in command and "RUNBOX_ADVERTISE_URL" not in command
            caps = ["--cap-add=" + cap for cap in ("CHOWN", "FOWNER", "DAC_OVERRIDE", "SETUID", "SETGID", "KILL")]
            c.run(name, {**tls, **injected}, "--read-only", "--tmpfs", "/tmp:rw,exec,nosuid,size=96m",
                  "--cap-drop", "ALL", *caps, "--security-opt", "no-new-privileges:true",
                  "--memory", "384m", "--cpus", "1", "--pids-limit", "160", "-v", c.tls + ":/tls:ro",
                  "-v", c.volume(name) + ":/workspace", "-p", f"127.0.0.1:{port}:8099",
                  "--entrypoint", "sh", IMAGE, "-c", command)
        c.wait_health(name)
        row = eventually(lambda: next((n for n in c.nodes() if n["endpoint"] == c.url(name)), None))
        assert row["status"] == "pending"
        c.admin("POST", "nodes/" + row["node_id"] + "/approve", 204)
        eventually(lambda: c.call(name, "GET", "/ready", expected=(200, 503))["status"] == "ready")
        assert c.admin("GET", "cluster/join")["token_id"] == config["token_id"]
        c.stop(name)
        print(name, "registered, approved and ready with the same rotated Join Token", flush=True)


def cluster(c):
    c.start("controller")
    c.admin("PATCH", "cluster/join", body={"approval": "manual"})
    initial_join = c.reveal_join_token()
    c.start("one", join=initial_join)
    row = eventually(lambda: next(iter(c.workers()), None))
    c.admin("POST", "nodes/" + row["node_id"] + "/approve", 204)
    eventually(lambda: c.workers()[0]["status"] == "ready")
    c.ports["command"] = unused_port()
    caps = ["--cap-add=" + cap for cap in ("CHOWN", "FOWNER", "DAC_OVERRIDE", "SETUID", "SETGID", "KILL")]
    c.run("command", dict(SSL_CERT_FILE="/tls/cert", RUNBOX_ADDR=":8099", RUNBOX_POOL_ENABLED="false",
                          RUNBOX_TLS_CERT="/tls/cert", RUNBOX_TLS_KEY="/tls/key"),
          "--cap-drop", "ALL", *caps, "--read-only", "--tmpfs", "/tmp:rw,exec,nosuid,size=96m",
          "--security-opt", "no-new-privileges:true", "--memory", "384m", "--cpus", "1", "--pids-limit", "160",
          "-v", c.tls + ":/tls:ro", "-v", c.volume("command") + ":/workspace",
          "-p", f"127.0.0.1:{c.ports['command']}:8099", "--entrypoint", "sleep", IMAGE, "200")
    c.start("two", join=initial_join)
    tenant = c.call("controller", "POST", "/v1/routes/resolve", BUSINESS,
                    headers={"X-Runbox-Identity": "task-0", "X-Runbox-Namespace": "other"})
    c.call("one", "POST", "/v1/jobs", tenant["access_token"], (200, 201, 202),
           {"command": "sleep 105", "timeout_seconds": 120})
    check_insights(c, "one", c.resolve("task-0")["access_token"])
    for i, seconds in enumerate((6, 10, 100, 105)):
        access = c.resolve("task-" + str(i))["access_token"]
        c.call("one", "POST", "/v1/jobs", access, (200, 201, 202), {"command": "sleep " + str(seconds), "timeout_seconds": 120})
    browser(c, "controller", initial_join)
    tasks = c.admin("GET", "tasks")
    assert not tasks["partial"] and sum(t["status"] == "canceled" for t in tasks["tasks"]) == 1
    eventually(lambda: len(c.workers()) == 3 and all(r["status"] == "ready" for r in c.workers()))
    eventually(lambda: c.call("command", "GET", "/ready", expected=(200, 503))["status"] == "ready")
    c.stop("command")
    rotated = c.admin("POST", "cluster/join/reveal")["join_token"]
    assert rotated and rotated != initial_join
    join_variants(c, rotated)


if __name__ == "__main__":
    with contextlib.ExitStack() as stack:
        c = Cluster(stack)
        if os.getenv("TEST_ADMIN_ROLE") != "standalone":
            cluster(c)
            c.stop("one")
            c.stop("two")
            c.stop("controller")
        if os.getenv("TEST_ADMIN_ROLE") != "controller":
            standalone(c)
