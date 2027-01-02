# Evaluate Runbox

Run [Sandbox Bench](https://aisandboxbench.com/methodology/) for command and file latency, plus [Harbor](https://docs.harborframework.com/sandboxes/custom-sandboxes) and [Inspect AI](https://inspect.aisi.org.uk/sandboxes.html) for scored workspace tasks. All three run against the real Runbox API. The launcher starts a disposable service, invokes the upstream tools and checks their reports. Only the upstream tools time operations and calculate scores.

[中文说明](../docs/benchmarks/evaluation.md) · [Archived reports](../docs/benchmarks/README.md)

## Prepare the host

Use a local Docker engine running Linux containers, Git, Bash, Node.js with npm, Bun 1.4.4 and Python 3.12. These commands use uv. Run at the repository root in Bash, including Git Bash on Windows. The first setup downloads dependencies.

```bash
uv venv --python 3.12 evaluations/harbor/.venv
if [ -f evaluations/harbor/.venv/bin/activate ]; then
  source evaluations/harbor/.venv/bin/activate
else
  source evaluations/harbor/.venv/Scripts/activate
fi
uv pip install -r evaluations/harbor/requirements.txt -r evaluations/inspect/requirements.txt -e evaluations/inspect ./sdk/python
npm --prefix sdk/node ci
npm --prefix sdk/node run build
bash evaluations/sandbox-bench/setup.sh
```

## Run all three

Build the revision you want to evaluate. To use an existing local image, skip the build and pass its exact tag to `--image`.

```bash
docker build -f deploy/docker/Dockerfile.minimal -t runbox:ci-minimal .
python evaluations/local.py --image runbox:ci-minimal --runs 3
```

With the same environment active, `make evaluate TEST_IMAGE=runbox:ci-minimal` runs the default three iterations. Use `--runs 1` for a quick check. The launcher obtains the pinned Linux Bun binary through npm, so its journal can flush directories on Windows hosts too. It expects a local Docker context with bind mount access to this checkout and the host temporary directory.

Runbox listens on a random loopback port. Its root is a 128 MiB tmpfs and the host container pool is disabled. A temporary administrator creates a group runner. Only the benchmark adapter needs a second, read-only credential to check deletion. The administrator credential stays outside evaluated tasks. The service and Linux runner each have one CPU, 512 MiB RAM and 128 processes as hard ceilings. Harbor and Inspect AI run on the host with one sandbox at a time. No model calls, production services or cloud accounts are needed.

## Inspect upstream results

Look in the printed `output/evaluations/<run>/` directory. Each invocation has independent output. An incomplete run, missing observation, incorrect score, trial error or unconfirmed cleanup fails the command.

| Path | Check |
| --- | --- |
| `environment.json` | Local image ID, architecture, limits, storage and harness revision |
| `sandbox-bench/<id>/index.html` and `results.md` | Upstream charts and summary |
| `sandbox-bench/<id>/results.json` and `samples.ndjson` | Seven successful observations per iteration, no remaining workspaces or cleanup errors |
| `harbor/oracle/<job>/result.json` | Reference solution receives 1, no exceptions |
| `harbor/nop/<job>/result.json` | Empty submission receives 0, no exceptions |
| `inspect/oracle/<eval>.json` | Reference solver receives accuracy 1.0, status `success` |
| `inspect/nop/<eval>.json` | Empty solver receives accuracy 0.0, status `success` |

Keep raw results private until reviewed. They may include host details, paths, environment fingerprints, task files and logs. Record the tested revision and image digest, CPU and memory limits, storage, network location, concurrency, cache state and iteration count alongside any comparison. Keep failed samples. Three local iterations check the integration. They cannot establish a leaderboard position or production throughput.

## Sandbox Bench adapter

[setup.sh](sandbox-bench/setup.sh) checks out [the pinned upstream suite](https://github.com/polishedsh/sandbox-sdk/tree/557626f34979363aa833b6be2d31f1cbf7fd7293/bench) into an ignored directory. The [connection patch](sandbox-bench/connection.patch) registers the endpoint and credential fingerprint for the run journal and connects the upstream existence check to Runbox. The [offline patch](sandbox-bench/offline.patch) disables public IP lookups by both the CLI and the fingerprint probe and updates the methodology note. Scenarios, timing, byte checks and report generation remain upstream. The adapter uses the repository's Node SDK.

The profile measures workspace creation through the first `true`, fingerprint, a warm `true`, 1 KiB and 10 MiB upload/download round trips with byte comparison, destruction and lifetime. The container is already running at `cold`. The observer must see the workspace before deletion and receive `404 not_found` afterwards. The pre-delete read adds to destruction time. Permission failures never count as deletion. Handles belong to one process. If interrupted against a separate service, check the `bench` namespace for leftover test identities.

For an existing **isolated test service** on Linux, set `RUNBOX_URL`, `RUNBOX_GROUP`, `RUNBOX_TOKEN` (group runner) and `RUNBOX_OBSERVER_TOKEN` (the test service's `RUNBOX_READONLY_TOKEN`) outside the command line. Use HTTPS or loopback HTTP. The read-only credential has broad visibility, so use a disposable service. Run `cd evaluations/sandbox-bench && bun run bench 3`. The direct CLI writes under `results/`. The local profile excludes stress, external package downloads, port previews, snapshots and pause/resume.

## Harbor environment

[runbox_env.py](harbor/runbox_env.py) implements Harbor's environment interface against the Python SDK. [The task](harbor/tasks/workspace/instruction.md) supplies two integers. The reference solution reads the input and writes their product. The verifier checks the file and writes Harbor's reward. Both trials get independent identities. The shared verifier is suitable for trusted fixtures only.

For a configured test group set `RUNBOX_URL`, `RUNBOX_GROUP` and a group runner `RUNBOX_TOKEN`. From the activated environment run the following in Bash.

```bash
cd evaluations/harbor
export PYTHONPATH="$PWD" HARBOR_TELEMETRY=0
harbor run -p tasks/workspace -a oracle -e runbox_env:RunboxEnvironment --n-concurrent 1
harbor run -p tasks/workspace -a nop -e runbox_env:RunboxEnvironment --n-concurrent 1
```

Use `docker_image = "runbox:configured"` in task definitions to opt into the group's installed tools. The adapter stages files under the workspace and executes commands as its UID. Keep task scripts workspace-relative, including `logs/verifier/reward.txt`. Runbox combines command output. Group resource and network policy applies. This profile excludes custom images, Dockerfiles, Compose, host mounts and account switching. Passing the fixture does not imply support for every Terminal-Bench task or an agent capability score.

## Inspect AI sandbox plugin

[runbox_inspect.py](inspect/runbox_inspect.py) registers the `runbox` `SandboxEnvironment` entry point (`[project.entry-points."inspect_ai"]`) backed by the Python SDK. Each sample gets an isolated `inspect-<uuid>` workspace identity, transfers sample files over `/v1/path`, runs commands as the workspace UID via `/v1/exec` and deletes the workspace during `sample_cleanup`. [workspace_task.py](inspect/workspace_task.py) runs the same multiplication task offline using `mockllm/model` with `oracle` and `nop` solvers.

With the plugin installed (`uv pip install -e evaluations/inspect`) and `RUNBOX_URL`, `RUNBOX_GROUP` and `RUNBOX_TOKEN` set, run `inspect eval` directly on any task written for workspace-relative paths:

```bash
cd evaluations/inspect
inspect eval workspace_task.py --model mockllm/model --sandbox runbox -T mode=oracle --max-sandboxes 1
inspect eval workspace_task.py --model mockllm/model --sandbox runbox -T mode=nop --max-sandboxes 1
```

You can also pass `SandboxEnvironmentSpec("runbox", RunboxSandboxConfig(group="...", namespace="...", isolation="shared"))` in Python tasks. The adapter enforces workspace-relative and `/workspace` paths, reports `SandboxUserUnsupportedError` on root or user-switch probes, and excludes Dockerfiles, Compose, `/tmp` sample setup scripts and `/var/tmp` injected tool daemons.

## Test the adapters

From the repository root with the same environment active, run these without Docker.

```bash
python -m unittest discover -s evaluations/harbor
python -m unittest discover -s evaluations/inspect
(cd evaluations/sandbox-bench && bun test provider.test.ts)
```
