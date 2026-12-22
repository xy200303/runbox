"""Run the storage matrix on a private, disposable Docker network."""
import contextlib
import os
from pathlib import Path
import secrets
import subprocess
import time


def docker(*args, env=None, stdin=None):
    return subprocess.check_output(["docker", *args], env=env, text=True, input=stdin).strip()


def main():
    image = os.environ.get("TEST_IMAGE", "runbox:ci")
    suffix = secrets.token_hex(6)
    network = "runbox-storage-" + suffix
    env = dict(os.environ, POSTGRES_PASSWORD=secrets.token_hex(24))
    probe = Path(__file__).with_name("storage_probe.py").read_text(encoding="utf-8")
    with contextlib.ExitStack() as stack:
        docker("network", "create", "--internal", network)
        stack.callback(docker, "network", "rm", network)
        def service(alias, *args):
            cid = docker("run", "-d", "--pull=never", "--network", network, "--network-alias", alias,
                         *args, env=env)
            stack.callback(docker, "rm", "-fv", cid)
            return cid
        pg = service("db", "-e", "POSTGRES_PASSWORD", "-e", "PGDATA=/tmp/db",
                     "--tmpfs", "/tmp:rw,size=384m", os.getenv("PG_IMAGE", "postgres:17-alpine"))
        service("cache", os.getenv("REDIS_IMAGE", "redis:7-alpine"),
                "redis-server", "--save", "", "--appendonly", "no")
        for _ in range(60):
            if subprocess.call(["docker", "exec", pg, "pg_isready", "-h", "127.0.0.1", "-U", "postgres"],
                               stdout=subprocess.DEVNULL) == 0:
                break
            time.sleep(.5)
        else:
            raise RuntimeError("isolated PostgreSQL failed to start")
        for name in ("memory", "redis"):
            docker("exec", pg, "createdb", "-U", "postgres", "runbox_" + name)
        args = ["run", "--rm", "-i", "--pull=never", "--network", network, "--read-only",
                "--tmpfs", "/tmp:rw,exec,nosuid,size=256m", "--cap-drop=ALL",
                "--security-opt", "no-new-privileges:true", "-e", "POSTGRES_PASSWORD"]
        args += ["--cap-add=" + cap for cap in ("CHOWN", "FOWNER", "DAC_OVERRIDE", "SETUID", "SETGID", "KILL")]
        print(docker(*args, "--entrypoint", "python3", image, "-", stdin=probe, env=env))
        for name in ("memory", "redis"):
            def query(statement):
                return docker("exec", pg, "psql", "-At", "-U", "postgres", "-d", "runbox_" + name, "-c", statement)
            assert query("select count(*) from identities where namespace='acme'") == "1"
            assert query("select count(*) from volume_bindings") == "1"
            assert query("select count(*) from tokens where length(digest)<>64") == "0"
            assert query("select count(*) from audit_events where action='settings.update'") == "4"
        print("PostgreSQL state and audit checked", flush=True)


if __name__ == "__main__":
    main()
