"""Exercise published client surfaces against a fresh local Linux runner."""

import asyncio
import json
import os
from pathlib import Path
import secrets
import subprocess
import sys
import urllib.parse
import urllib.request

from runbox import AdminClient, Client, FileUpload, Identity, RunboxError, TokenRole


async def verify_mcp(client):
    async with client.mcp() as session:
        tools = await session.list_tools()
        assert {"execute_command", "create_session", "exec_session", "close_session"} <= {tool.name for tool in tools.tools}
        started = await session.call_tool("create_session", {"runtime": "shell"})
        sid = json.loads(started.content[0].text)["id"]
        wrote = await session.call_tool("exec_session", {"id": sid, "code": "n=42"})
        assert json.loads(wrote.content[0].text)["exit_code"] == 0
        read = await session.call_tool("exec_session", {"id": sid, "code": "echo $n"})
        assert json.loads(read.content[0].text)["stdout"] == "42\n"
        await session.call_tool("close_session", {"id": sid})
        result = await session.call_tool("read_file", {"path": "code/a.py"})
        assert "modern" in result.content[0].text, result


def verify_python(base, token):
    with Client(base, token, "python", timeout=12) as client:
        client.wait_ready()
        sid = client.create_session("python")["id"]
        assert client.session(sid)["status"] == "idle"
        client.exec_session(sid, "n = 41")
        assert client.exec_session(sid, "print(n+1)")["stdout"] == "42\n"
        assert client.close_session(sid)["status"] == "closed"
        assert not client.sessions()
        client.write_text("code/a.py", "first\nsecond\n")
        client.edit_text("code/a.py", [{"old_text": "second", "new_text": "modern"}])
        assert client.read_text("code/a.py", start_line=2)["content"] == "modern\n"
        result = client.exec("rg -n -g '*.py' -- modern code")
        assert result["exit_code"] == 0 and "code/a.py:2:modern" in result["stdout"]
        diff = "--- a/code/a.py\n+++ b/code/a.py\n@@ -1,2 +1,2 @@\n-first\n+updated\n modern\n"
        assert not client.apply_patch(diff, check=True)["applied"]
        assert client.apply_patch(diff)["applied"]
        assert client.read_text("code/a.py")["content"] == "updated\nmodern\n"
        files = [FileUpload("a/in.txt", data=b"a"), FileUpload("b/in.txt", data=b"b")]
        assert client.exec("cat a/in.txt b/in.txt", files=files)["stdout"] == "ab"
        client.upload("data/输入 文件.txt", b"round trip")
        assert b"".join(client.iter_path("data/输入 文件.txt")) == b"round trip"
        transfer = client.create_transfer("GET", "data/输入 文件.txt", max_bytes=10)
        url = base + "/v1/path?" + urllib.parse.urlencode({"path": transfer["path"]})
        req = urllib.request.Request(url, headers={"Authorization": "Bearer " + transfer["token"]})
        with urllib.request.urlopen(req, timeout=5) as resp:
            assert resp.read() == b"round trip"
        signed = client.presign("GET", "data/输入 文件.txt", max_bytes=10)
        assert signed.startswith(base + "/v1/path?") and "signature=" in signed
        with urllib.request.urlopen(signed, timeout=5) as resp:
            assert resp.read() == b"round trip"
        plain = client.exec("echo check > out/probe", skip_outputs=True, files=[FileUpload("extra", data=b"x")])
        assert plain["exit_code"] == 0 and not plain.get("files")
        assert client.read_text("out/probe")["content"] == "check\n"
        job_id = client.start_job("echo start; sleep 8")["id"]
        assert client.jobs()[0]["id"] == job_id
        assert client.job(job_id)["status"] == "running"
        assert "start" in client.job_output(job_id, wait_ms=2000)["output"]
        assert client.stop_job(job_id)["status"] == "canceled"
        events = list(client.exec_stream("echo stream; exit 3"))
        assert events[0]["data"] == "stream\n" and events[-1]["result"]["exit_code"] == 3
        with client.terminal("exec /bin/sh -i") as term:
            term.send("resize", rows=28, cols=98)
            term.send("input", data="sleep 10\n")
            # Confirm that the foreground program is running, then send ^C.
            for _ in range(30):
                if client.exec("ps -o args= -u $(id -u) | grep -q '^sleep 10$'")["exit_code"] == 0:
                    break
            else:
                raise AssertionError("terminal command did not start")
            term.send("interrupt")
            term.send("input", data="stty size; exit 2\n")
            output = ""
            while True:
                event = term.receive(timeout=5)
                if event["type"] == "exit":
                    assert event["result"]["exit_code"] == 2 and "28 98" in output
                    break
                output += event["data"]
        asyncio.run(verify_mcp(client))
        try:
            client.read_text("code/a.py", identity=Identity("node"))
        except RunboxError as exc:
            assert exc.status == 404
        else:
            raise AssertionError("workspace leak")
        print("Python SDK passed", flush=True)


def verify_admin(base, env):
    with AdminClient(env["RUNBOX_ADMIN_URL"], env["RUNBOX_ADMIN_TOKEN"]) as admin:
        group = admin.group("default")
        group.shared.ensure_dir("python/中文")
        group.shared.write_text("python/中文/SKILL.md", "工具")
        assert group.shared.read_text("python/中文/SKILL.md") == "工具"
        assert group.shared.list("python")["entries"][0]["name"] == "中文"
        group.ensure_mount("python", "skills", "children")
        assert group.list_mounts()[0]["readonly"]
        with Client(base, env["RUNBOX_ADMIN_TOKEN"], "python") as user:
            assert user.read_text("skills/中文/SKILL.md")["content"] == "工具"
        group.delete_mount("skills")
        group.shared.remove("python")
        spec = admin.openapi()
        assert spec["openapi"] == "3.1.0"
        transfer = spec["paths"]["/identities/{hash}/transfers"]["post"]
        assert "201" in transfer["responses"] and "files.read" in transfer["x-permissions-all"]
        assert admin.preview_cleanup(600)["eligible"] == 0
        assert admin.overview()["node"]["volume"]["available"]
        assert "node" not in admin.overview(namespace="sdk")
        assert any(ns["namespace"] == "sdk" for ns in admin.list_namespaces())
        assert admin.list_tasks("sdk")
        stats = admin.insights(window="1h", namespace="sdk")
        assert stats["completed"] and "machines" not in stats
        workspace = admin.list_identities(namespace="sdk")["identities"][0]
        assert admin.browse_workspace(workspace["identity_hash"])["entries"]
        key = workspace["identity_hash"]
        assert admin.read_workspace_text(key, "目录/输入 file", namespace="sdk") == "go"
        admin.write_workspace_text(key, "目录/输入 file", "go")
        assert admin.manage_workspace_files(key, "create", ["python.txt"]) == [{"path": "python.txt"}]
        block = bytes(range(256)) * 256
        admin.upload_workspace_file(key, "python.bin", (block for _ in range(128)))
        total = 0
        for part in admin.download_workspace_file(key, "python.bin", len(block)):
            assert part == block
            total += len(part)
        assert total == 8 << 20
        page = admin.list_identities(limit=1)
        assert len(page["identities"]) == 1 and page["next"]
        assert page["identities"] != admin.list_identities(after=page["next"])["identities"]
        assert admin.get_settings()["effective"]["max_queue"] == 2
        assert admin.update_settings(max_queue=3)["effective"]["max_queue"] == 3
        grant = admin.create_token("business", ["files.read"], namespaces=["sdk"])
        token = admin.rotate_token(grant["id"])
        with Client(base, token["token"], "go", namespace="sdk") as client:
            assert client.read_text("目录/输入 file")["content"] == "go"
            admin.revoke_token(token["id"])
            try:
                client.read_text("目录/输入 file")
            except RunboxError as exc:
                assert exc.status == 401
            else:
                raise AssertionError("revocation failed")
        assert any(row["id"] == grant["id"] and row["revoked_at"] for row in admin.list_tokens())
        assert admin.list_audit()[0]["target"] == token["id"]
    print("Python management SDK passed", flush=True)


def verify_examples(env):
    examples = {
        "python": [sys.executable, "examples/python/quickstart.py"],
        "node": ["node", "examples/node/quickstart.mjs"],
        "go": ["go", "run", "./examples/go"],
    }
    # Windows' system bash launches WSL without the current process environment.
    bash = os.getenv("RUNBOX_TEST_BASH") if os.name == "nt" else "bash"
    if bash:
        examples["curl"] = [bash, "examples/curl.sh"]

    root = Path(__file__).resolve().parents[2]
    with AdminClient(env["RUNBOX_URL"], env["RUNBOX_ADMIN_TOKEN"]) as admin:
        grant = admin.create_role_token(TokenRole.GROUP_RUNNER, groups=["default"], label="examples")
        for name, command in examples.items():
            identity = "demo-" + name
            demo = dict(env, RUNBOX_TOKEN=grant["token"], RUNBOX_NAMESPACE="examples",
                        RUNBOX_IDENTITY=identity)
            demo.pop("RUNBOX_ADMIN_TOKEN")
            answer = subprocess.check_output(command, cwd=root, env=demo, text=True, timeout=90)
            assert answer.strip() == "42", (command, answer)
            with Client(env["RUNBOX_URL"], grant["token"], identity, namespace="examples") as client:
                assert client.read_text("answer.txt")["content"].strip() == "42"
        admin.revoke_token(grant["id"])
    print("Workspace examples passed", flush=True)


def main():
    master = secrets.token_hex(24)
    env = dict(os.environ, RUNBOX_TOKEN=master, RUNBOX_ADMIN_TOKEN=master)
    image = os.environ.get("TEST_IMAGE", "runbox:ci")
    args = ["docker", "run", "--rm", "--pull=never", "-d", "--read-only",
            "--tmpfs", "/tmp:rw,exec,nosuid,size=128m", "--cap-drop=ALL",
            "--security-opt", "no-new-privileges:true", "-p", "127.0.0.1::8099",
            "-e", "RUNBOX_POOL_ENABLED=false",
            "-e", "RUNBOX_ADMIN_ENABLED=1",
            "-e", "RUNBOX_ROOT=/tmp/runbox", "-e", "RUNBOX_TOKEN"]
    args += ["--cap-add=" + cap for cap in ("CHOWN","FOWNER","DAC_OVERRIDE","SETUID","SETGID","KILL")]
    if os.getenv("RUNBOX_TEST_BINARY"):
        binary = Path(os.environ["RUNBOX_TEST_BINARY"]).resolve(strict=True)
        args.extend(["--mount", f"type=bind,source={binary},target=/usr/local/bin/runboxd,readonly"])
    container = subprocess.check_output([*args, image], env=env, text=True).strip()
    try:
        address = subprocess.check_output(["docker", "port", container, "8099/tcp"], text=True).strip()
        base = "http://" + address
        verify_python(base, env["RUNBOX_TOKEN"])
        env["RUNBOX_URL"] = base
        env["RUNBOX_ADMIN_URL"] = base
        go_env = dict(env)
        for key in ("GOOS", "GOARCH", "CGO_ENABLED"):
            go_env.pop(key, None)
        subprocess.run(["go", "test", "-tags=integration", "-count=1", "./tests/integration"],
                       env=go_env, check=True, timeout=160)
        verify_examples(go_env)
        verify_admin(base, env)
        script = Path(__file__).with_name("node_sdk.mjs")
        subprocess.run(["node", str(script)], env=dict(env, RUNBOX_URL=base), check=True, timeout=60)
    finally:
        subprocess.run(["docker", "stop", "-t", "5", container], check=True, stdout=subprocess.DEVNULL)


if __name__ == "__main__":
    main()
