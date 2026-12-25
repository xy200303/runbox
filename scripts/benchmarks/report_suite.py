"""Run from the repository root. All Linux workloads use disposable containers."""
import argparse
import datetime
import hashlib
import json
import os
from pathlib import Path
import platform
import re
import shutil
import subprocess as sp
import sys
import tempfile
import time

ROOT = Path(__file__).resolve().parents[1]
DATA = ROOT / "docs/benchmarks/data"
LINUX = dict(os.environ, GOOS="linux", GOARCH="amd64", CGO_ENABLED="0")
FLAGS = ["-trimpath", "-ldflags=-s -w"]
DOCKER = ["docker", "run", "--rm", "--pull=never", "-i", "--network=none", "--read-only",
          "--tmpfs", "/tmp:rw,exec,nosuid,size=768m", "--cpus=2", "--memory=2g", "--pids-limit=256",
          "--security-opt", "no-new-privileges:true", "--cap-drop=ALL"]
DOCKER += ["--cap-add=" + c for c in "CHOWN FOWNER SETUID SETGID DAC_OVERRIDE KILL".split()]


def now():
    return datetime.datetime.now().astimezone().isoformat(timespec="seconds")


def save(name, data):
    (DATA / (name + ".json")).write_text(json.dumps(data, indent=2, ensure_ascii=False) + "\n", encoding="utf-8")


def read(*args):
    return sp.check_output(args, text=True, encoding="utf-8").strip()


def fingerprint():
    paths = ["cmd", "internal", "sdk", "go.mod", "go.sum", "tests/integration", "deploy"]
    files = sorted(set(read("git", "ls-files", "-co", "--exclude-standard", "--", *paths).splitlines()))
    digest = hashlib.sha256()
    for name in files:
        if Path(name).is_file():
            digest.update(name.encode() + b"\0" + hashlib.sha256(Path(name).read_bytes()).digest())
    return digest.hexdigest()


def prepare(tmp, base):
    binary = tmp / "runboxd"
    sp.run(["go", "build", *FLAGS, "-o", str(binary), "./cmd/runboxd"], env=LINUX, check=True)
    digest = hashlib.sha256(binary.read_bytes()).hexdigest()
    def image_hash(tag):
        return read("docker", "run", "--rm", "--network=none", "--pull=never", "--entrypoint",
                    "sha256sum", tag, "/usr/local/bin/runboxd").split()[0]
    original = read("docker", "image", "inspect", "--format", "{{.Id}}", base)
    image = original
    if image_hash(image) != digest:
        (tmp / "Dockerfile").write_text(f"FROM {base}\nCOPY --chmod=0755 runboxd /usr/local/bin/runboxd\n")
        image = read("docker", "build", "-q", "--network=none", "--pull=false", str(tmp)).splitlines()[-1]
    if image_hash(image) != digest:
        raise RuntimeError("Image does not match source")
    print("Verified", image, digest, flush=True)
    return dict(base=original, image=image, binary=digest, source=fingerprint(), head=read("git", "rev-parse", "HEAD"),
                dirty=bool(read("git", "status", "--porcelain")), measured=now(), host=platform.platform(),
                go=read("go", "version"), node=read("node", "-v"), python=platform.python_version(),
                docker=read("docker", "info", "--format", "{{.ServerVersion}} {{.KernelVersion}} {{.NCPU}} {{.MemTotal}}"))


def suite(tmp, meta):
    evidence = dict(environment=meta, checks={})
    image = meta["image"]
    def run(key, args, **kwargs):
        print("Running", key, flush=True)
        t = time.perf_counter()
        proc = sp.run(args, stdout=sp.PIPE, stderr=sp.STDOUT, timeout=600, **kwargs)
        out = proc.stdout.decode("utf-8", "replace").replace("\r\n", "\n")
        record = dict(exit=proc.returncode, seconds=round(time.perf_counter() - t, 3), finished=now())
        if key == "race":
            events = [json.loads(x) for x in out.splitlines() if x.startswith("{")]
            record["tests"] = [{"package": e["Package"], "test": e.get("Test"), "outcome": e["Action"]}
                               for e in events if e["Action"] in ("fail", "pass", "skip")]
            record["coverage"] = [e["Output"].strip() for e in events if "coverage:" in e.get("Output", "")]
        elif key.startswith("linux"):
            record["tests"] = re.findall(r"^\s*--- (PASS|SKIP|FAIL): (\S+)", out, re.M)
        elif key == "integration":
            record["tests"] = re.findall(r"^(test_\w+) \(", out, re.M)
            record["summary"] = out.strip().splitlines()[-3:]
        else:
            record["log"] = out.replace(str(ROOT), "<root>").strip().splitlines()
        if proc.returncode or (key == "format" and out.strip()):
            print(out[-2300:], flush=True)
            record["failed"] = True
        evidence["checks"][key] = record
        save("suite", evidence)
        print(key, record["exit"], record["seconds"], flush=True)

    run("race", ["go", "test", "-race", "-cover", "-count=1", "-json", "./..."])
    run("vet", ["go", "vet", "./..."])
    run("modules", ["go", "mod", "verify"])
    run("format", ["gofmt", "-l", "cmd", "internal", "sdk/go", "examples/go"])
    env = dict(os.environ, PYTHONPATH="sdk/python/src", TEST_IMAGE=image)
    run("python", [sys.executable, "-X", "utf8", "-m", "unittest", "discover", "-s", "sdk/python/tests", "-v"], env=env)
    npm = shutil.which("npm.cmd") or "npm"
    run("node", [npm, "--prefix", "sdk/node", "test"])
    for pkg in ("server", "workspace", "runner", "executor", "identity", "store", "config"):
        sp.run(["go", "test", "-c", *FLAGS, "-o", str(tmp / pkg), "./internal/" + pkg], env=LINUX, check=True)
        run("linux_" + pkg, [*DOCKER, "-v", str(tmp) + ":/checks:ro", "--entrypoint",
                              "/usr/local/bin/tini", image, "--", "/checks/" + pkg, "-test.v", "-test.timeout=150s"])
    run("integration", [*DOCKER, "--entrypoint", "/usr/local/bin/tini", image, "--", "python3", "-", "-v"],
        input=Path("tests/integration/test_runbox.py").read_bytes())
    run("sdk_integration", [sys.executable, "-X", "utf8", "tests/integration/test_sdks.py"], env=env)
    if any(v.get("failed") for v in evidence["checks"].values()):
        raise SystemExit("One or more checks failed")


def measure(tmp, meta):
    image = meta["image"]
    binary = tmp / "workspace"
    sp.run(["go", "test", "-c", *FLAGS, "-o", str(binary), "./internal/workspace"], env=LINUX, check=True)
    result = read(*DOCKER, "-v", str(tmp) + ":/checks:ro", "--entrypoint", "/checks/workspace", image,
                  "-test.run=^$", "-test.bench=BenchmarkWorkspaceScans", "-test.benchmem",
                  "-test.benchtime=3x", "-test.count=5")
    save("scans", dict(environment=meta, log=result.splitlines()))
    data = sp.check_output([*DOCKER, "--entrypoint", "/usr/local/bin/tini", image, "--", "python3", "-"],
                           input=Path("validation/report_probe.py").read_bytes(), timeout=600)
    results = json.loads(data)
    save("probe", dict(environment=meta, **results))
    if not results["controls"] or any(not row["passed"] for row in results["controls"]):
        raise SystemExit("Control mismatch. See data/probe.json.")


if __name__ == "__main__":
    os.chdir(ROOT)
    parser = argparse.ArgumentParser()
    parser.add_argument("phase", choices=["suite", "measure"])
    parser.add_argument("--base", default="runbox:agent-dev")
    options = parser.parse_args()
    DATA.mkdir(parents=True, exist_ok=True)
    with tempfile.TemporaryDirectory() as folder:
        path = Path(folder)
        (suite if options.phase == "suite" else measure)(path, prepare(path, options.base))
