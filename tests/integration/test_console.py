"""Browser acceptance checks against isolated Linux services. No production data."""
import contextlib
import json
import os
import shlex
import subprocess
import sys
from pathlib import Path

from test_cluster import Cluster, ADMIN, BUSINESS, JOIN, SCOPE, IMAGE, unused_port, eventually


def browser(c, role):
    env = dict(os.environ, RUNBOX_TEST_ADMIN_URL=c.url("admin"), RUNBOX_TEST_ADMIN_TOKEN=ADMIN,
               RUNBOX_TEST_JOIN=JOIN, RUNBOX_TEST_ROLE=role)
    observer = c.admin("POST", "tokens", 201, {"purpose": "admin", "permissions": ["settings.read"]})
    env["RUNBOX_TEST_READONLY"] = observer["token"]
    if role == "controller":
        tenant = c.admin("POST", "tokens", 201, {"purpose": "admin", "permissions": ["monitor.read"],
                                                "namespaces": ["acme"]})
        c.redactions.add(tenant["token"])
        env.update(RUNBOX_TEST_CONTAINER=c.services["command"], RUNBOX_TEST_ENDPOINT=c.url("command"),
                   RUNBOX_TEST_TENANT=tenant["token"])
    exe = Path("C:/Program Files/Google/Chrome/Application/chrome.exe")
    if sys.platform == "win32" and exe.exists():
        env.setdefault("RUNBOX_CHROME", str(exe))
    subprocess.run(["node", "console/test/browser.mjs"], env=env, check=True, timeout=135)


def standalone(c):
    c.start_local()
    c.call("local", "GET", "/", expected=404)
    c.call("local", "POST", "/v1/jobs", BUSINESS, (200, 201, 202), {"command": "sleep 100"}, SCOPE)
    browser(c, "standalone")
    assert c.admin("GET", "settings")["effective"]["max_queue"] == 0
    assert c.admin("GET", "tasks")["tasks"][0]["status"] == "canceled"
    c.stop("local")


def join_variants(c, token):
    """Exercise the other three command forms after the browser's native join."""
    c.redactions.add(token)
    config = c.admin("GET", "cluster/join")
    render = """
    import { command } from './console/src/join.ts'
    const { controller, options, token } = JSON.parse(process.env.TEST_RENDER)
    process.stdout.write(command(controller, '0.4.0', options, token))
    """
    tls = dict(SSL_CERT_FILE="/tls/cert", RUNBOX_TLS_CERT="/tls/cert", RUNBOX_TLS_KEY="/tls/key")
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
            assert argv[-2:] == ["xy200303/runbox:v0.4.0", "--role=worker"]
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
    c.start("one")
    row = eventually(lambda: next(iter(c.nodes()), None))
    c.admin("POST", "nodes/" + row["node_id"] + "/approve", 204)
    eventually(lambda: c.nodes()[0]["status"] == "ready")
    # An installed runboxd in a disposable host. Feed the browser's native POSIX
    # command over stdin, with a trusted CA and a fresh volume already mounted.
    c.ports["command"] = unused_port()
    caps = ["--cap-add=" + cap for cap in ("CHOWN", "FOWNER", "DAC_OVERRIDE", "SETUID", "SETGID", "KILL")]
    c.run("command", dict(SSL_CERT_FILE="/tls/cert", RUNBOX_ADDR=":8099",
                          RUNBOX_TLS_CERT="/tls/cert", RUNBOX_TLS_KEY="/tls/key"),
          "--cap-drop", "ALL", *caps, "--read-only", "--tmpfs", "/tmp:rw,exec,nosuid,size=96m",
          "--security-opt", "no-new-privileges:true", "--memory", "384m", "--cpus", "1", "--pids-limit", "160",
          "-v", c.tls + ":/tls:ro", "-v", c.volume("command") + ":/workspace",
          "-p", f"127.0.0.1:{c.ports['command']}:8099", "--entrypoint", "sleep", IMAGE, "200")
    c.start("two")
    # Concurrent work outside the observer's namespace must be visible only
    # to the full administrator. Keep one permitted job running after a stop.
    tenant = c.call("controller", "POST", "/v1/routes/resolve", BUSINESS,
                    headers={"X-Runbox-Identity": "task-0", "X-Runbox-Namespace": "other"})
    c.call("one", "POST", "/v1/jobs", tenant["access_token"], (200, 201, 202),
           {"command": "sleep 105", "timeout_seconds": 120})
    for i, seconds in enumerate((6, 10, 100, 105)):
        access = c.resolve("task-" + str(i))["access_token"]
        c.call("one", "POST", "/v1/jobs", access, (200, 201, 202), {"command": "sleep " + str(seconds), "timeout_seconds": 120})
    browser(c, "controller")
    tasks = c.admin("GET", "tasks")
    assert not tasks["partial"] and sum(t["status"] == "canceled" for t in tasks["tasks"]) == 1
    eventually(lambda: len(c.nodes()) == 3 and all(r["status"] == "ready" for r in c.nodes()))
    eventually(lambda: c.call("command", "GET", "/ready", expected=(200, 503))["status"] == "ready")
    c.stop("command")
    rotated = c.admin("POST", "cluster/join/reveal")["join_token"]
    assert rotated and rotated != JOIN
    join_variants(c, rotated)


if __name__ == "__main__":
    with contextlib.ExitStack() as stack:
        c = Cluster(stack)
        if os.getenv("TEST_CONSOLE_ROLE") != "standalone":
            cluster(c)
            c.stop("one")
            c.stop("two")
            c.stop("controller")
        if os.getenv("TEST_CONSOLE_ROLE") != "controller":
            standalone(c)
