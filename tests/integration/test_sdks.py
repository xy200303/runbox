"""Exercise published client surfaces against a fresh local Linux runner."""

import asyncio
import os
from pathlib import Path
import secrets
import subprocess

from runbox import Client, Identity, RunboxError


async def verify_mcp(client):
    async with client.mcp() as session:
        tools = await session.list_tools()
        assert "execute_command" in {tool.name for tool in tools.tools}
        result = await session.call_tool("read_file", {"path": "code/a.py"})
        assert "modern" in result.content[0].text, result


def verify_python(base, token):
    with Client(base, token, Identity(token="python"), timeout=12) as client:
        client.wait_ready()
        client.write_text("code/a.py", "first\nsecond\n")
        client.edit_text("code/a.py", [{"old_text": "second", "new_text": "modern"}])
        assert client.read_text("code/a.py", start_line=2)["content"] == "modern\n"
        result = client.exec("rg -n -g '*.py' -- modern code")
        assert result["exit_code"] == 0 and "code/a.py:2:modern" in result["stdout"]
        diff = "--- a/code/a.py\n+++ b/code/a.py\n@@ -1,2 +1,2 @@\n-first\n+updated\n modern\n"
        assert not client.apply_patch(diff, check=True)["applied"]
        assert client.apply_patch(diff)["applied"]
        assert client.read_text("code/a.py")["content"] == "updated\nmodern\n"
        client.upload("input.txt", b"round trip")
        assert b"".join(client.iter_path("files/input.txt")) == b"round trip"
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
            client.read_text("code/a.py", identity=Identity(token="node"))
        except RunboxError as exc:
            assert exc.status == 404
        else:
            raise AssertionError("workspace leak")
        print("Python SDK passed", flush=True)


def main():
    env = dict(os.environ, RUNBOX_API_KEY=secrets.token_hex(24))
    image = os.environ.get("TEST_IMAGE", "runbox:ci")
    args = ["docker", "run", "--rm", "--pull=never", "-d", "--read-only",
            "--tmpfs", "/tmp:rw,exec,nosuid,size=128m", "--cap-drop=ALL",
            "--security-opt", "no-new-privileges:true", "-p", "127.0.0.1::8099",
            "-e", "RUNBOX_ROOT=/tmp/runbox", "-e", "RUNBOX_API_KEY"]
    args += ["--cap-add=" + cap for cap in ("CHOWN","FOWNER","DAC_OVERRIDE","SETUID","SETGID","KILL")]
    container = subprocess.check_output([*args, image], env=env, text=True).strip()
    try:
        address = subprocess.check_output(["docker", "port", container, "8099/tcp"], text=True).strip()
        base = "http://" + address
        verify_python(base, env["RUNBOX_API_KEY"])
        script = Path(__file__).with_name("node_sdk.mjs")
        subprocess.run(["node", str(script)], env=dict(env, RUNBOX_URL=base), check=True, timeout=60)
    finally:
        subprocess.run(["docker", "stop", "-t", "5", container], check=True, stdout=subprocess.DEVNULL)


if __name__ == "__main__":
    main()
