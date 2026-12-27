# Validation

Use the [v0.4.0 measurement and reproduction guide](../../docs/benchmarks/README.md) for current results, source data and the report. The active measurement scripts are `workspace_scale.py`, `report_probe.py` and `gateway_parallel.py`. See [integration tests](../../tests/integration/) for current service and SDK checks.

## Historical validation

The remaining notes describe earlier versions. Their configuration, request formats and totals apply only to those historical builds.

| Script | What it does | Checks |
| --- | --- | --- |
| `rbtest.py security` | Auth, identity headers, cross-tenant reads, traversal and encoding, container escapes, resource limits | 78 |
| `deep.py` | Hardlinks, FIFOs, symlink races, `/proc` visibility, kernel escapes, request smuggling, archive limits, UID recycling | 36 |
| `obfuscation.py` | Base64/hex/eval payloads, nested scripts, path splicing, dynamic `unshare`/`chroot`, setuid copies, repeated attempts | 26 |
| `rbtest.py perf` | exec latency, concurrency throughput, upload/download, Range reads, many files | 16 |

## Running against a local instance

```bash
docker run -d --name rb -p 8099:8099 \
  -e RUNBOX_API_KEY=test-key-123 -e RUNBOX_UID_MAX=40000 \
  -v rb-data:/workspace xy200303/runbox:latest

RB_PORT=8099 RB_KEY=test-key-123 python scripts/benchmarks/rbtest.py security
RB_PORT=8099 RB_CONTAINER=rb     python scripts/benchmarks/deep.py
RB_PORT=8099                     python scripts/benchmarks/obfuscation.py
RB_PORT=8099                     python scripts/benchmarks/rbtest.py perf
```

`deep.py` shells out to `docker exec <container> cat /etc/hostname` for the
symlink-race assertion; point `RB_CONTAINER` at the container name you started.

## Reading the output

Every check prints `PASS`/`FAIL` with the observed status or response fragment,
and the script exits non-zero if anything failed. The suite is written for a
disposable instance: it creates hundreds of identities, writes megabytes into
workspaces and intentionally trips quota and concurrency limits.

## What the suites do not cover

Kernel exploits, gVisor or microVM isolation, hard filesystem quotas, egress
filtering and multi-replica routing. Those need a different environment; the
[validation page](https://runbox.xyun.dev/validation) lists the mitigated
residual risks.
