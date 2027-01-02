"""Start an isolated local Runbox, invoke upstream evaluation CLIs and check their reports."""

import argparse
from collections import Counter
from contextlib import contextmanager
from datetime import datetime, timezone
import json
import os
from pathlib import Path
import secrets
import shutil
import subprocess
import sys
import tarfile
from tempfile import TemporaryDirectory
import time

from runbox import AdminClient

ROOT = Path(__file__).resolve().parents[1]
BENCH = ROOT / "evaluations/sandbox-bench"
HARBOR = ROOT / "evaluations/harbor"
INSPECT = ROOT / "evaluations/inspect"
BUN_VERSION = "1.4.4"
CONTAINER_LIMITS = ("--cpus=1", "--memory=512m", "--memory-swap=512m", "--pids-limit=128")
SCENARIOS = ("cold", "fingerprint", "command", "files-1kb", "files-10mb", "destroy", "sandbox-lifetime")


def capture(*cmd, **kwargs):
    return subprocess.check_output(cmd, text=True, **kwargs).strip()


def install_bun(directory, arch):
    # Run the journal on Linux. Flushing a directory fails on native Windows.
    platform = {"amd64": "x64", "arm64": "aarch64"}[arch]
    package = f"@oven/bun-linux-{platform}@{BUN_VERSION}"
    archive = capture(shutil.which("npm") or "npm", "pack", "--prefer-offline",
                      "--ignore-scripts", "--silent", package, cwd=directory)
    tools = directory / "tools"
    tools.mkdir()
    binary = tools / "bun"
    with tarfile.open(directory / archive) as tar, binary.open("wb") as output:
        with tar.extractfile("package/bin/bun") as stream:
            shutil.copyfileobj(stream, output)
    binary.chmod(0o755)
    return tools


@contextmanager
def instance(image):
    admin, observer = secrets.token_hex(32), secrets.token_hex(32)
    args = [
        "docker", "run", "--rm", "-d", "--pull=never", "--read-only",
        "--tmpfs", "/tmp:rw,exec,nosuid,size=128m", *CONTAINER_LIMITS,
        "--cap-drop=ALL",
        "--security-opt", "no-new-privileges:true", "-p", "127.0.0.1::8099",
        "-e", "RUNBOX_POOL_ENABLED=false", "-e", "RUNBOX_ADMIN_ENABLED=1",
        "-e", "RUNBOX_ROOT=/tmp/runbox", "-e", "RUNBOX_READONLY_TOKEN", "-e", "RUNBOX_TOKEN",
    ]
    args += ["--cap-add=" + c for c in ("CHOWN", "FOWNER", "DAC_OVERRIDE", "SETUID", "SETGID", "KILL")]
    cid = capture(*args, image, env=dict(os.environ, RUNBOX_TOKEN=admin, RUNBOX_READONLY_TOKEN=observer))
    try:
        url = "http://" + capture("docker", "port", cid, "8099/tcp")
        with AdminClient(url, admin) as client:
            for attempt in range(30):
                try:
                    client.overview()
                    break
                except Exception:
                    if attempt == 29:
                        raise
                    time.sleep(0.3)
            runner = client.create_role_token("group_runner", groups=["default"], label="evaluation")["token"]
        yield cid, url, runner, observer
    finally:
        subprocess.run(["docker", "stop", "-t", "4", cid], check=True, stdout=subprocess.DEVNULL)


def report(output):
    paths = list(output.glob("*/result*.json"))
    if len(paths) != 1:
        raise RuntimeError(f"Expected one upstream report in {output}")
    return json.loads(paths[0].read_text(encoding="utf-8"))


def sandbox_bench(image, cid, runner, observer, tools, output, runs):
    output.mkdir()
    cwd = "/opt/runbox/evaluations/sandbox-bench"
    args = [
        "docker", "run", "--rm", "--pull=never", "--network", "container:" + cid,
        *CONTAINER_LIMITS,
        "--cap-drop=ALL", "--security-opt", "no-new-privileges:true",
        "--workdir", cwd, "--entrypoint", "/tools/bun", "-e", "RUNBOX_TOKEN",
        "-e", "RUNBOX_OBSERVER_TOKEN", "-e", "RUNBOX_URL=http://127.0.0.1:8099",
    ]
    for local, remote in [(tools, "/tools"), (BENCH, cwd),
                          (ROOT / "sdk/node/dist", "/opt/runbox/sdk/node/dist"),
                          (ROOT / "sdk/node/node_modules", "/opt/runbox/sdk/node/node_modules")]:
        args += ["--mount", f"type=bind,source={local},target={remote},readonly"]
    args += ["--mount", f"type=bind,source={output},target={cwd}/results", image, "run.ts", str(runs)]
    subprocess.run(args, check=True, env=dict(os.environ, RUNBOX_TOKEN=runner, RUNBOX_OBSERVER_TOKEN=observer))
    data = report(output)
    if data["metadata"]["clientLocation"] or any(
        (s.get("fingerprint") or {}).get("egress") for s in data["samples"]
    ):
        raise RuntimeError("Unexpected public IP metadata in local run")
    samples = Counter((s["iteration"], s["scenario"]) for s in data["samples"]
                      if s["provider"] == "runbox" and s["outcome"]["kind"] == "sample")
    expected = Counter((i, name) for i in range(runs) for name in SCENARIOS)
    if samples != expected or len(data["samples"]) != len(expected):
        raise RuntimeError("Sandbox Bench has failed, skipped or missing observations")
    if data["cleanup"] != [{"provider": "runbox", "remaining": [], "error": None}]:
        raise RuntimeError("Sandbox Bench did not confirm cleanup")


def harbor(url, runner, output, agent, expected):
    cli = Path(sys.executable).with_name("harbor.exe" if os.name == "nt" else "harbor")
    env = {k: v for k, v in os.environ.items() if not k.upper().startswith("RUNBOX_")}
    env.update(PYTHONPATH=str(HARBOR), HARBOR_TELEMETRY="0", HF_HUB_OFFLINE="1",
               RUNBOX_URL=url, RUNBOX_TOKEN=runner, NO_PROXY="localhost,127.0.0.1", PYTHONUTF8="1")
    subprocess.run([cli, "run", "-p", "tasks/workspace", "-a", agent, "-e",
                    "runbox_env:RunboxEnvironment", "--n-concurrent", "1", "--jobs-dir", output],
                   check=True, cwd=HARBOR, env=env)
    data = report(output)
    stats = data["stats"]
    if (data["n_total_trials"] != 1 or stats["n_completed_trials"] != 1 or
            stats["n_errored_trials"] or stats["evals"][agent + "__adhoc"]["metrics"][0]["mean"] != expected):
        raise RuntimeError(f"Unexpected Harbor result for {agent}, expected {expected}")


def inspect_ai(url, runner, output, mode, expected):
    cli = Path(sys.executable).with_name("inspect.exe" if os.name == "nt" else "inspect")
    env = {k: v for k, v in os.environ.items() if not k.upper().startswith("RUNBOX_")}
    env.update(PYTHONPATH=str(INSPECT), HF_HUB_OFFLINE="1",
               RUNBOX_URL=url, RUNBOX_TOKEN=runner, NO_PROXY="localhost,127.0.0.1", PYTHONUTF8="1")
    subprocess.run([cli, "eval", "workspace_task.py", "--model", "mockllm/model",
                    "--sandbox", "runbox", "-T", f"mode={mode}", "--max-sandboxes", "1",
                    "--ctl-server", "false", "--display", "none",
                    "--log-format", "json", "--log-dir", str(output)],
                   check=True, cwd=INSPECT, env=env)
    paths = list(output.glob("*.json"))
    if len(paths) != 1:
        raise RuntimeError(f"Expected one Inspect AI JSON log in {output}")
    data = json.loads(paths[0].read_text(encoding="utf-8"))
    results = data.get("results") or {}
    accuracy = ((results.get("scores") or [{}])[0].get("metrics") or {}).get("accuracy", {}).get("value")
    if (data.get("status") != "success" or results.get("total_samples") != 1 or
            results.get("completed_samples") != 1 or accuracy != expected):
        raise RuntimeError(f"Unexpected Inspect AI result for {mode}, expected {expected}")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--image", default="runbox:ci-minimal", help="Local Runbox Linux image")
    parser.add_argument("--runs", type=int, default=3, help="Sandbox Bench iterations")
    args = parser.parse_args()
    if args.runs < 1:
        parser.error("--runs must be positive")
    for required in [BENCH / ".upstream/bench/src/cli.ts", BENCH / "node_modules",
                     ROOT / "sdk/node/dist/index.js", ROOT / "sdk/node/node_modules"]:
        if not required.exists():
            parser.error(f"Missing {required}. Follow evaluations/README.md first")
    for patch in ("connection.patch", "offline.patch"):
        subprocess.run(["git", "apply", "--reverse", "--check", "--unidiff-zero", "../" + patch],
                       cwd=BENCH / ".upstream", check=True)
    image = json.loads(capture("docker", "image", "inspect", args.image))[0]
    run_id = datetime.now(timezone.utc).strftime("%Y%m%dT%H%M%SZ-") + secrets.token_hex(3)
    output = ROOT / "output/evaluations" / run_id
    output.mkdir(parents=True)
    print(f"Reports in {output}", flush=True)
    details = {
        "image": args.image, "image_id": image["Id"], "architecture": image["Architecture"],
        "container_limits": CONTAINER_LIMITS, "storage": "128 MiB tmpfs", "pool": False,
        "iterations": args.runs, "concurrency": 1, "bun": BUN_VERSION,
        "sandbox_bench_revision": capture("git", "rev-parse", "HEAD", cwd=BENCH / ".upstream"),
    }
    (output / "environment.json").write_text(json.dumps(details, indent=2) + "\n", encoding="utf-8")
    with TemporaryDirectory() as tmp:
        tools = install_bun(Path(tmp), image["Architecture"])
        with instance(image["Id"]) as (cid, url, runner, observer):
            sandbox_bench(image["Id"], cid, runner, observer, tools, output / "sandbox-bench", args.runs)
            for agent, expected in (("oracle", 1), ("nop", 0)):
                harbor(url, runner, output / "harbor" / agent, agent, expected)
            for mode, expected in (("oracle", 1.0), ("nop", 0.0)):
                inspect_ai(url, runner, output / "inspect" / mode, mode, expected)
    print("Sandbox Bench, Harbor (oracle=1, nop=0) and Inspect AI (oracle=1, nop=0) verified.")


if __name__ == "__main__":
    main()
