"""Empirical Linux benchmark for Runbox v0.5.0 host container pool, bare-disk channel, and SQLite cluster.

Runs inside a Linux host-simulating runner with /var/run/docker.sock and a shared
Docker-VM host path (/tmp/runbox-v050-bench) so runboxd spawns real shared,
dedicated, and ephemeral runbox-exec containers via Docker Engine API.
"""

import contextlib
import datetime
import hashlib
import http.client
import json
import math
import os
import platform
import secrets
import shutil
import socket
import statistics
import subprocess as sp
import sys
import time
import urllib.parse
from pathlib import Path

CLOCK = time.perf_counter_ns
IMAGE = os.environ.get("RUNBOX_BENCH_IMAGE", "xy200303/runbox:v0.5.0")
HOST_BASE = Path(os.environ.get("RUNBOX_BENCH_HOST_DIR", "/tmp/runbox-v050-bench"))
RUNBOXD = os.environ.get("RUNBOXD_BIN", "/usr/local/bin/runboxd")


def ms(t0):
    return round((CLOCK() - t0) / 1e6, 6)


def quantiles(seq):
    ordered = sorted(seq)
    n = len(ordered)
    return {
        "n": n,
        "p50": round(statistics.median(ordered), 3),
        "p95": round(ordered[math.ceil(0.95 * n) - 1], 3),
        "p99": round(ordered[math.ceil(0.99 * n) - 1], 3),
    }


def require(cond, msg):
    if not cond:
        raise RuntimeError(str(msg))


def free_ports(count):
    socks = []
    ports = []
    try:
        for _ in range(count):
            s = socket.socket(socket.AF_INET, socket.SOCK_STREAM)
            s.bind(("127.0.0.1", 0))
            socks.append(s)
            ports.append(s.getsockname()[1])
        return ports
    finally:
        for s in socks:
            s.close()


class HTTPClient:
    def __init__(self, addr, token, identity="bench", namespace=None):
        self.addr = addr
        self.token = token
        self.identity = identity
        self.namespace = namespace
        self.conn = http.client.HTTPConnection(addr, timeout=45)

    def close(self):
        self.conn.close()

    def request(self, method, path, body=None, headers=None, auth=True):
        h = {}
        if auth and self.token:
            h["Authorization"] = "Bearer " + self.token
        if auth and self.identity:
            h["X-Runbox-Identity"] = self.identity
        if auth and self.namespace:
            h["X-Runbox-Namespace"] = self.namespace
        if isinstance(body, dict):
            body = json.dumps(body).encode("utf-8")
            h["Content-Type"] = "application/json"
        elif body is not None:
            h.setdefault("Content-Type", "application/octet-stream")
        if headers:
            h.update(headers)
        t0 = CLOCK()
        try:
            self.conn.request(method, path, body=body, headers=h)
            resp = self.conn.getresponse()
            raw = resp.read()
        except (http.client.HTTPException, ConnectionError):
            self.conn.close()
            self.conn = http.client.HTTPConnection(self.addr, timeout=45)
            t0 = CLOCK()
            self.conn.request(method, path, body=body, headers=h)
            resp = self.conn.getresponse()
            raw = resp.read()
        elapsed = ms(t0)
        ctype = resp.getheader("Content-Type", "")
        if raw and "application/json" in ctype:
            raw = json.loads(raw)
        return resp.status, raw, elapsed

    def ok(self, method, path, body=None, headers=None, statuses=(200,), auth=True):
        st, out, elapsed = self.request(method, path, body=body, headers=headers, auth=auth)
        require(st in statuses, (self.addr, method, path, st, str(out)[:240]))
        return out, elapsed


@contextlib.contextmanager
def start_daemon(tag, role="standalone", pool_enabled=True, root_dir=None, extra_env=None):
    base = HOST_BASE / tag
    if root_dir is None:
        if base.exists():
            shutil.rmtree(base, ignore_errors=True)
        base.mkdir(parents=True, exist_ok=True)
        data_dir = base / "data"
    else:
        data_dir = Path(root_dir)
    sock_dir = base / "sockets"
    data_dir.mkdir(parents=True, exist_ok=True)
    sock_dir.mkdir(parents=True, exist_ok=True)

    biz_port, adm_port = free_ports(2)
    addr = f"127.0.0.1:{biz_port}"
    adm_addr = f"127.0.0.1:{adm_port}"
    token = (extra_env or {}).get("RUNBOX_TOKEN") or secrets.token_hex(32)
    admin_token = (extra_env or {}).get("RUNBOX_ADMIN_TOKEN") or secrets.token_hex(32)

    env = dict(
        os.environ,
        RUNBOX_ROOT=str(data_dir),
        RUNBOX_ADDR=addr,
        RUNBOX_TOKEN=token,
        RUNBOX_ADMIN_ENABLED="true",
        RUNBOX_ADMIN_ADDR=adm_addr,
        RUNBOX_ADMIN_TOKEN=admin_token,
        RUNBOX_SHUTDOWN_TIMEOUT="6s",
        RUNBOX_POOL_ENABLED="true" if pool_enabled else "false",
        RUNBOX_POOL_IMAGE=IMAGE,
        RUNBOX_POOL_AUTO_PULL="false",
        RUNBOX_POOL_SOCK_DIR=str(sock_dir),
        RUNBOX_DOCKER_SOCKET="/var/run/docker.sock",
    )
    if extra_env:
        env.update(extra_env)

    cmd = [RUNBOXD, f"--role={role}"]
    log_path = base / f"{tag}-{role}.log"
    log_f = open(log_path, "ab")
    proc = sp.Popen(cmd, env=env, stdout=log_f, stderr=sp.STDOUT)
    info = {
        "addr": addr,
        "admin_addr": adm_addr,
        "url": f"http://{addr}",
        "admin_url": f"http://{adm_addr}",
        "token": token,
        "admin_token": admin_token,
        "data_dir": data_dir,
        "sock_dir": sock_dir,
        "log_path": log_path,
        "proc": proc,
    }
    probe = HTTPClient(addr, token, identity=None)
    adm = HTTPClient(adm_addr, admin_token, identity=None)
    try:
        for _ in range(250):
            if proc.poll() is not None:
                log_f.flush()
                tail = log_path.read_text(encoding="utf-8", errors="replace")[-1200:]
                raise RuntimeError(f"runboxd ({tag}/{role}) exited early ({proc.returncode}):\n{tail}")
            try:
                st, body, _ = probe.request("GET", "/ready", auth=False)
                if st == 200 and body.get("status") == "ready":
                    break
            except OSError:
                pass
            time.sleep(0.05)
        else:
            raise RuntimeError(f"runboxd ({tag}/{role}) did not become healthy")
        yield info, adm
    finally:
        probe.close()
        adm.close()
        if proc.poll() is None:
            proc.terminate()
            try:
                proc.wait(timeout=12)
            except sp.TimeoutExpired:
                proc.kill()
                proc.wait()
        log_f.close()


def experiment_dual_channel():
    """Compare single-container in-process exec vs host UDS exec.sock proxy & bare-disk fast file/Presign."""
    out = {}

    # 1) In-process direct execution baseline (pool_enabled=False)
    direct_exec = []
    container_transfers = {1: {"put": [], "get": [], "presign_put": [], "presign_get": []},
                           8: {"put": [], "get": [], "presign_put": [], "presign_get": []},
                           16: {"put": [], "get": [], "presign_put": [], "presign_get": []}}
    with start_daemon("direct-base", pool_enabled=False) as (info, _):
        c = HTTPClient(info["addr"], info["token"], identity="direct-user")
        for i in range(-5, 60):
            body, dt = c.ok("POST", "/v1/exec", {"command": "printf ok", "skip_outputs": True})
            require(body["exit_code"] == 0 and body["stdout"] == "ok", "direct exec")
            if i >= 0:
                direct_exec.append(dt)
        mib = 1 << 20
        for sz in (1, 8, 16):
            for i in range(-2, 10):
                payload = hashlib.shake_256(f"direct-{sz}-{i}".encode()).digest(sz * mib)
                digest = hashlib.sha256(payload).hexdigest()
                res, put_ms = c.ok("PUT", "/v1/path?path=fast/blob.bin", payload, statuses=(200, 201))
                require(res["size"] == len(payload), "size")
                got, get_ms = c.ok("GET", "/v1/path?path=fast/blob.bin")
                require(hashlib.sha256(got).hexdigest() == digest, "get sha")

                ps_put, _ = c.ok("POST", "/v1/transfers",
                                 {"method": "PUT", "path": "fast/ps.bin", "max_bytes": len(payload), "presign": True},
                                 statuses=(201,))
                _, pput_ms = c.ok("PUT", ps_put["url"], payload, statuses=(200, 201), auth=False)
                ps_get, _ = c.ok("POST", "/v1/transfers",
                                 {"method": "GET", "path": "fast/ps.bin", "max_bytes": len(payload), "presign": True},
                                 statuses=(201,))
                pgot, pget_ms = c.ok("GET", ps_get["url"], auth=False)
                require(hashlib.sha256(pgot).hexdigest() == digest, "presign sha")
                if i >= 0:
                    container_transfers[sz]["put"].append(put_ms)
                    container_transfers[sz]["get"].append(get_ms)
                    container_transfers[sz]["presign_put"].append(pput_ms)
                    container_transfers[sz]["presign_get"].append(pget_ms)
        c.close()

    # 2) Host pool mode (pool_enabled=True): UDS exec.sock -> shared runbox-exec + bare-disk fast channel
    uds_exec = []
    host_transfers = {1: {"put": [], "get": [], "presign_put": [], "presign_get": []},
                      8: {"put": [], "get": [], "presign_put": [], "presign_get": []},
                      16: {"put": [], "get": [], "presign_put": [], "presign_get": []}}
    with start_daemon("host-dual", pool_enabled=True, extra_env={"RUNBOX_DEDICATED_IDLE_TTL": "2s"}) as (info, _):
        c = HTTPClient(info["addr"], info["token"], identity="uds-user")
        # Warm shared container first so shared startup isn't mixed into steady-state UDS forwarding
        body, shared_boot_ms = c.ok("POST", "/v1/exec", {"command": "printf ok", "skip_outputs": True})
        require(body["stdout"] == "ok", "uds warm")
        for i in range(-5, 60):
            body, dt = c.ok("POST", "/v1/exec", {"command": "printf ok", "skip_outputs": True})
            require(body["exit_code"] == 0 and body["stdout"] == "ok", "uds exec")
            if i >= 0:
                uds_exec.append(dt)

        mib = 1 << 20
        for sz in (1, 8, 16):
            for i in range(-2, 10):
                payload = hashlib.shake_256(f"host-{sz}-{i}".encode()).digest(sz * mib)
                digest = hashlib.sha256(payload).hexdigest()
                res, put_ms = c.ok("PUT", "/v1/path?path=fast/blob.bin", payload, statuses=(200, 201))
                require(res["size"] == len(payload), "host size")
                got, get_ms = c.ok("GET", "/v1/path?path=fast/blob.bin")
                require(hashlib.sha256(got).hexdigest() == digest, "host get sha")

                ps_put, _ = c.ok("POST", "/v1/transfers",
                                 {"method": "PUT", "path": "fast/ps.bin", "max_bytes": len(payload), "presign": True},
                                 statuses=(201,))
                _, pput_ms = c.ok("PUT", ps_put["url"], payload, statuses=(200, 201), auth=False)
                ps_get, _ = c.ok("POST", "/v1/transfers",
                                 {"method": "GET", "path": "fast/ps.bin", "max_bytes": len(payload), "presign": True},
                                 statuses=(201,))
                pgot, pget_ms = c.ok("GET", ps_get["url"], auth=False)
                require(hashlib.sha256(pgot).hexdigest() == digest, "host presign sha")
                if i >= 0:
                    host_transfers[sz]["put"].append(put_ms)
                    host_transfers[sz]["get"].append(get_ms)
                    host_transfers[sz]["presign_put"].append(pput_ms)
                    host_transfers[sz]["presign_get"].append(pget_ms)
        c.close()

    def summarize_tx(group):
        res = {}
        for sz, cols in group.items():
            res[str(sz)] = {}
            for k, arr in cols.items():
                q = quantiles(arr)
                q["median_mib_s"] = round(statistics.median(sz * 1000.0 / t for t in arr), 2)
                res[str(sz)][k] = q
        return res

    d_q = quantiles(direct_exec)
    u_q = quantiles(uds_exec)
    out["exec_comparison"] = {
        "direct_inproc_ms": d_q,
        "host_uds_shared_ms": u_q,
        "uds_proxy_overhead_p50_ms": round(u_q["p50"] - d_q["p50"], 3),
        "shared_first_container_boot_ms": round(shared_boot_ms, 3),
    }
    out["container_transfers"] = summarize_tx(container_transfers)
    out["host_bare_disk_transfers"] = summarize_tx(host_transfers)
    print("Experiment A (dual channel) OK", file=sys.stderr)
    return out


def experiment_three_tiers():
    """Measure 3-tier container pool latencies: shared warm, dedicated cold/warm/wake, ephemeral cold/warm-pool."""
    tiers = {}

    # Part 1: shared warm, dedicated cold, dedicated warm, dedicated idle-reap + zero-wakeup file IO + Wake-on-Traffic
    with start_daemon("host-tiers", pool_enabled=True,
                      extra_env={"RUNBOX_DEDICATED_IDLE_TTL": "2s", "RUNBOX_WARM_POOL_SIZE": "0"}) as (info, adm):
        # Warm shared
        sc = HTTPClient(info["addr"], info["token"], identity="tier-shared")
        sc.ok("POST", "/v1/exec", {"command": "printf ok", "skip_outputs": True},
              headers={"X-Runbox-Isolation": "shared"})
        shared_warm = []
        for i in range(-5, 30):
            body, dt = sc.ok("POST", "/v1/exec", {"command": "printf ok", "skip_outputs": True},
                             headers={"X-Runbox-Isolation": "shared"})
            require(body["stdout"] == "ok", "shared warm")
            if i >= 0:
                shared_warm.append(dt)
        sc.close()

        # Dedicated cold (10 distinct identities)
        ded_cold = []
        ded_clients = []
        for idx in range(10):
            dc = HTTPClient(info["addr"], info["token"], identity=f"ded-user-{idx}")
            body, dt = dc.ok("POST", "/v1/exec",
                             {"command": f"printf 'ded-{idx}' > note.txt && cat note.txt", "skip_outputs": True},
                             headers={"X-Runbox-Isolation": "dedicated"})
            require(body["stdout"] == f"ded-{idx}", "ded cold")
            ded_cold.append(dt)
            ded_clients.append(dc)

        # Dedicated warm (30 calls on ded-user-0 while active)
        ded_warm = []
        for i in range(-5, 30):
            body, dt = ded_clients[0].ok("POST", "/v1/exec", {"command": "cat note.txt", "skip_outputs": True},
                                         headers={"X-Runbox-Isolation": "dedicated"})
            require(body["stdout"] == "ded-0", "ded warm")
            if i >= 0:
                ded_warm.append(dt)

        # Wait for pool reaper (ReapInterval=15s, IdleTTL=2s) to reap ALL 10 idle dedicated containers
        reaped_after_s = None
        t_reap = time.monotonic()
        for _ in range(70):
            ov, _ = adm.ok("GET", "/admin/v1/overview")
            if ov.get("node", {}).get("pool", {}).get("dedicated_active") == 0:
                reaped_after_s = round(time.monotonic() - t_reap, 2)
                break
            time.sleep(0.5)
        require(reaped_after_s is not None, "dedicated containers did not reap when idle")

        # Verify bare-disk file read & Presign upload on sleeping dedicated-user-0 cause ZERO container wakeup!
        raw_note, _ = ded_clients[0].ok("GET", "/v1/path?path=note.txt",
                                        headers={"X-Runbox-Isolation": "dedicated"})
        require(raw_note == b"ded-0", "sleeping bare-disk read")
        ps_up, _ = ded_clients[0].ok("POST", "/v1/transfers",
                                     {"method": "PUT", "path": "asleep.txt", "max_bytes": 64, "presign": True},
                                     headers={"X-Runbox-Isolation": "dedicated"},
                                     statuses=(201,))
        ded_clients[0].ok("PUT", ps_up["url"], b"written-while-asleep", statuses=(200, 201), auth=False)
        ov_check, _ = adm.ok("GET", "/admin/v1/overview")
        zero_wakeup_verified = ov_check.get("node", {}).get("pool", {}).get("dedicated_active") == 0
        require(zero_wakeup_verified, "file channel unexpectedly woke sleeping dedicated container!")

        # Measure Wake-on-Traffic across all 10 sleeping dedicated identities!
        ded_wake = []
        for idx, dc in enumerate(ded_clients):
            expected = "written-while-asleep" if idx == 0 else f"ded-{idx}"
            target_file = "asleep.txt" if idx == 0 else "note.txt"
            body, dt = dc.ok("POST", "/v1/exec", {"command": f"cat {target_file}", "skip_outputs": True},
                             headers={"X-Runbox-Isolation": "dedicated"})
            require(body["stdout"] == expected, f"ded wake {idx}")
            ded_wake.append(dt)
            dc.close()

        # Ephemeral cold (--network=none, warm_pool_size=0): 12 trials (2 warmup + 10 measured)
        eph_cold = []
        ec = HTTPClient(info["addr"], info["token"], identity="eph-cold-user")
        for i in range(-2, 10):
            # Also verify --network=none has only the loopback interface in /sys/class/net!
            body, dt = ec.ok(
                "POST", "/v1/exec",
                {"command": "ls -1 /sys/class/net | tr '\\n' ','", "skip_outputs": True},
                headers={"X-Runbox-Isolation": "ephemeral", "X-Runbox-Stateless": "true"},
            )
            ifaces = [x.strip() for x in body["stdout"].strip(",").split(",") if x.strip()]
            require(ifaces == ["lo"], f"ephemeral expected loopback only, got {ifaces}")
            if i >= 0:
                eph_cold.append(dt)
        ec.close()

    # Part 2: Ephemeral with pre-warmed standby pool (RUNBOX_WARM_POOL_SIZE=4)
    eph_warm_pool = []
    with start_daemon("host-warmpool", pool_enabled=True,
                      extra_env={"RUNBOX_WARM_POOL_SIZE": "4"}) as (info, adm_w):
        ec = HTTPClient(info["addr"], info["token"], identity="eph-warm-user")
        for i in range(-2, 15):
            # Wait until standby pool has replenished at least 1 pre-warmed container
            for _ in range(120):
                ov, _ = adm_w.ok("GET", "/admin/v1/overview")
                if ov.get("node", {}).get("pool", {}).get("warm_standby", 0) >= 1:
                    break
                time.sleep(0.1)
            else:
                raise RuntimeError("warm standby pool did not replenish")
            body, dt = ec.ok(
                "POST", "/v1/exec",
                {"command": "printf ok", "skip_outputs": True},
                headers={"X-Runbox-Isolation": "ephemeral", "X-Runbox-Stateless": "true"},
            )
            require(body["stdout"] == "ok", "ephemeral warm hit")
            if i >= 0:
                eph_warm_pool.append(dt)
        ec.close()

    cold_q = quantiles(eph_cold)
    warm_q = quantiles(eph_warm_pool)
    tiers["shared_warm_ms"] = quantiles(shared_warm)
    tiers["dedicated_cold_ms"] = quantiles(ded_cold)
    tiers["dedicated_warm_ms"] = quantiles(ded_warm)
    tiers["dedicated_wake_on_traffic_ms"] = quantiles(ded_wake)
    tiers["dedicated_zero_wakeup_on_bare_disk_io"] = zero_wakeup_verified
    tiers["ephemeral_cold_net_none_ms"] = cold_q
    tiers["ephemeral_warm_standby_hit_ms"] = warm_q
    tiers["ephemeral_warm_speedup_x"] = round(cold_q["p50"] / warm_q["p50"], 2) if warm_q["p50"] > 0 else 0
    print("Experiment B (3-tier pool) OK", file=sys.stderr)
    return tiers


def experiment_sqlite_primary_and_migration():
    """Measure standalone -> SQLite primary lossless promotion, route latency, and P2P live migration."""
    res = {}
    promo_base = HOST_BASE / "sqlite-cluster"
    if promo_base.exists():
        shutil.rmtree(promo_base, ignore_errors=True)
    primary_data = promo_base / "primary-data"
    primary_data.mkdir(parents=True, exist_ok=True)
    shared_token = secrets.token_hex(32)
    admin_token = secrets.token_hex(32)
    join_token = "rbj_" + secrets.token_hex(24)

    # Step 1: Start as standalone, create 8 historical workspaces (4 x 1 MiB, 4 x 8 MiB)
    expected_hashes = {}
    mib = 1 << 20
    with start_daemon("cluster-node1-standalone", role="standalone", pool_enabled=True,
                      root_dir=primary_data,
                      extra_env={"RUNBOX_TOKEN": shared_token, "RUNBOX_ADMIN_TOKEN": admin_token}) as (info, _):
        for idx in range(8):
            sz_mib = 1 if idx < 4 else 8
            payload = hashlib.shake_256(f"legacy-ws-{idx}".encode()).digest(sz_mib * mib)
            expected_hashes[f"legacy-{idx}"] = (sz_mib, hashlib.sha256(payload).hexdigest())
            c = HTTPClient(info["addr"], shared_token, identity=f"legacy-{idx}", namespace="acme")
            c.ok("PUT", "/v1/path?path=dataset/model.bin", payload, statuses=(200, 201))
            c.close()

    # Step 2: Promote the exact same data directory in-place to SQLite --role=primary, and enroll --role=worker!
    p_biz, _ = free_ports(2)
    primary_adv = f"http://127.0.0.1:{p_biz}"
    # Reserve distinct ports for primary and worker explicitly
    p_biz, p_adm, w_biz, w_adm = free_ports(4)
    p_addr, p_adm_addr = f"127.0.0.1:{p_biz}", f"127.0.0.1:{p_adm}"
    w_addr, w_adm_addr = f"127.0.0.1:{w_biz}", f"127.0.0.1:{w_adm}"
    p_url, w_url = f"http://{p_addr}", f"http://{w_addr}"

    p_sock = promo_base / "p-sock"
    w_data = promo_base / "worker-data"
    w_sock = promo_base / "w-sock"
    for d in (p_sock, w_data, w_sock):
        d.mkdir(parents=True, exist_ok=True)

    base_env = dict(
        os.environ,
        RUNBOX_SHUTDOWN_TIMEOUT="6s",
        RUNBOX_POOL_ENABLED="true",
        RUNBOX_POOL_IMAGE=IMAGE,
        RUNBOX_POOL_AUTO_PULL="false",
        RUNBOX_DOCKER_SOCKET="/var/run/docker.sock",
        RUNBOX_ALLOW_HTTP_CLUSTER="true",
    )
    p_env = dict(
        base_env,
        RUNBOX_ROOT=str(primary_data),
        RUNBOX_POOL_SOCK_DIR=str(p_sock),
        RUNBOX_ADDR=p_addr,
        RUNBOX_ADVERTISE_URL=p_url,
        RUNBOX_CONTROLLER_URL=p_url,
        RUNBOX_TOKEN=shared_token,
        RUNBOX_ADMIN_ENABLED="true",
        RUNBOX_ADMIN_ADDR=p_adm_addr,
        RUNBOX_ADMIN_TOKEN=admin_token,
        RUNBOX_JOIN_TOKEN=join_token,
        RUNBOX_JOIN_KEY=secrets.token_hex(32),
        RUNBOX_SCHEDULABLE="true",
    )
    w_env = dict(
        base_env,
        RUNBOX_POOL_ENABLED="false",
        RUNBOX_ROOT=str(w_data),
        RUNBOX_POOL_SOCK_DIR=str(w_sock),
        RUNBOX_ADDR=w_addr,
        RUNBOX_ADVERTISE_URL=w_url,
        RUNBOX_CONTROLLER_URL=p_url,
        RUNBOX_JOIN_TOKEN=join_token,
    )

    p_proc = sp.Popen([RUNBOXD, "--role=primary"], env=p_env, stdout=sp.DEVNULL, stderr=sp.DEVNULL)
    w_proc = None
    p_adm_client = HTTPClient(p_adm_addr, admin_token, identity=None)
    p_biz_client = HTTPClient(p_addr, shared_token, identity=None)
    try:
        for _ in range(200):
            require(p_proc.poll() is None, "primary exited early")
            try:
                st, h, _ = p_biz_client.request("GET", "/ready", auth=False)
                if st == 200 and h.get("status") == "ready":
                    break
            except OSError:
                pass
            time.sleep(0.05)
        else:
            raise RuntimeError("primary not ready")

        p_adm_client.ok("PATCH", "/admin/v1/cluster/join", {"approval": "auto"})
        w_proc = sp.Popen([RUNBOXD, "--role=worker"], env=w_env, stdout=sp.DEVNULL, stderr=sp.DEVNULL)
        w_health = HTTPClient(w_addr, None, identity=None)
        nodes = []
        for _ in range(250):
            require(w_proc.poll() is None, "worker exited early")
            body, _ = p_adm_client.ok("GET", "/admin/v1/nodes")
            nodes = body.get("nodes", [])
            if len(nodes) == 2 and all(n["status"] == "ready" for n in nodes):
                try:
                    st, wh, _ = w_health.request("GET", "/ready", auth=False)
                    if st == 200 and wh.get("status") == "ready":
                        break
                except OSError:
                    pass
            time.sleep(0.05)
        else:
            raise RuntimeError(f"2-node SQLite cluster not ready: {nodes}")
        w_health.close()

        primary_node = next(n for n in nodes if n.get("local") or n["endpoint"] == p_url)
        worker_node = next(n for n in nodes if n["node_id"] != primary_node["node_id"])

        # Verify all 8 historical standalone workspaces were automatically adopted onto primary_node!
        adopted_ok = 0
        for name, (_, digest) in expected_hashes.items():
            route, _ = p_biz_client.ok(
                "POST", "/v1/routes/resolve",
                headers={"X-Runbox-Identity": name, "X-Runbox-Namespace": "acme"},
            )
            require(route["node_id"] == primary_node["node_id"], f"legacy {name} misrouted to {route['node_id']}")
            rc = HTTPClient(p_addr, route["access_token"], identity=None)
            raw, _ = rc.ok("GET", "/v1/path?path=dataset/model.bin")
            require(hashlib.sha256(raw).hexdigest() == digest, f"legacy {name} sha mismatch")
            rc.close()
            adopted_ok += 1

        # Measure 32 fresh identity route resolutions on built-in SQLite Primary
        first_route_ms, first_exec_ms, repeat_exec_ms = [], [], []
        placed_counts = {primary_node["node_id"]: 0, worker_node["node_id"]: 0}
        cached_grants = {}
        for i in range(32):
            ident = f"fresh-{i}"
            route, r_ms = p_biz_client.ok(
                "POST", "/v1/routes/resolve",
                headers={"X-Runbox-Identity": ident, "X-Runbox-Namespace": "bench"},
            )
            first_route_ms.append(r_ms)
            placed_counts[route["node_id"]] = placed_counts.get(route["node_id"], 0) + 1
            host_addr = urllib.parse.urlparse(route["endpoint"]).netloc
            cached_grants[ident] = (host_addr, route["access_token"])
            hc = HTTPClient(host_addr, route["access_token"], identity=None)
            out, e1_ms = hc.ok("POST", "/v1/exec", {"command": "printf ok", "skip_outputs": True})
            require(out["stdout"] == "ok", "sqlite cluster first exec")
            first_exec_ms.append(e1_ms)
            out2, e2_ms = hc.ok("POST", "/v1/exec", {"command": "printf ok", "skip_outputs": True})
            require(out2["stdout"] == "ok", "sqlite cluster repeat exec")
            repeat_exec_ms.append(e2_ms)
            hc.close()

        # Measure P2P streaming live migration of the 8 adopted workspaces (4 x 1 MiB + 4 x 8 MiB = 36 MiB)
        # Migrate one-by-one by identity_hash so we get exact per-size migration latency (1 MiB vs 8 MiB)!
        mig_1mib_ms, mig_8mib_ms = [], []
        for name, (sz_mib, digest) in expected_hashes.items():
            key = hashlib.sha256(f"acme\x00{name}".encode("utf-8")).hexdigest()
            mig_res, m_ms = p_adm_client.ok(
                "POST", f"/admin/v1/nodes/{primary_node['node_id']}/migrate",
                {"target_node_id": worker_node["node_id"], "identity_hash": key},
            )
            require(mig_res["moved"] == 1, f"migrate failed: {mig_res}")
            if sz_mib == 1:
                mig_1mib_ms.append(m_ms)
            else:
                mig_8mib_ms.append(m_ms)
            # Verify route immediately points to worker_node and SHA-256 matches on destination disk!
            new_route, _ = p_biz_client.ok(
                "POST", "/v1/routes/resolve",
                headers={"X-Runbox-Identity": name, "X-Runbox-Namespace": "acme"},
            )
            require(new_route["node_id"] == worker_node["node_id"], "post-migrate route did not switch")
            wc = HTTPClient(w_addr, new_route["access_token"], identity=None)
            raw, _ = wc.ok("GET", "/v1/path?path=dataset/model.bin")
            require(hashlib.sha256(raw).hexdigest() == digest, "post-migrate sha mismatch")
            wc.close()

        res["adopted_workspaces_verified"] = adopted_ok
        res["sqlite_primary_placement"] = {
            "primary_local": placed_counts[primary_node["node_id"]],
            "worker_remote": placed_counts[worker_node["node_id"]],
        }
        res["sqlite_route_resolve_ms"] = quantiles(first_route_ms)
        res["sqlite_first_exec_ms"] = quantiles(first_exec_ms)
        res["sqlite_repeat_exec_ms"] = quantiles(repeat_exec_ms)
        q1 = quantiles(mig_1mib_ms)
        q1["median_mib_s"] = round(statistics.median(1.0 * 1000.0 / t for t in mig_1mib_ms), 2)
        q8 = quantiles(mig_8mib_ms)
        q8["median_mib_s"] = round(statistics.median(8.0 * 1000.0 / t for t in mig_8mib_ms), 2)
        res["live_migration"] = {
            "workspace_1mib": q1,
            "workspace_8mib": q8,
        }
    finally:
        p_adm_client.close()
        p_biz_client.close()
        for pr in (w_proc, p_proc):
            if pr is not None and pr.poll() is None:
                pr.terminate()
                try:
                    pr.wait(timeout=10)
                except sp.TimeoutExpired:
                    pr.kill()
                    pr.wait()
        shutil.rmtree(promo_base, ignore_errors=True)

    print("Experiment C (SQLite primary & live migration) OK", file=sys.stderr)
    return res


def cleanup_bench_containers():
    """Ensure any leftover runbox-managed containers or bench temp dirs are cleaned."""
    try:
        sock = "/var/run/docker.sock"
        if os.path.exists(sock):
            s = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
            s.settimeout(5)
            s.connect(sock)
            filt = urllib.parse.quote('{"label":["runbox.managed=true"]}')
            req = f"GET /containers/json?all=1&filters={filt} HTTP/1.0\r\nHost: docker\r\n\r\n"
            s.sendall(req.encode())
            chunks = []
            while True:
                buf = s.recv(65536)
                if not buf:
                    break
                chunks.append(buf)
            s.close()
            raw = b"".join(chunks).split(b"\r\n\r\n", 1)[-1]
            for item in json.loads(raw.decode("utf-8", errors="replace") or "[]"):
                cid = item["Id"]
                ds = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
                ds.settimeout(5)
                ds.connect(sock)
                ds.sendall(f"DELETE /containers/{cid}?force=1&v=1 HTTP/1.0\r\nHost: docker\r\n\r\n".encode())
                ds.recv(4096)
                ds.close()
    except Exception:
        pass
    if HOST_BASE.exists():
        shutil.rmtree(HOST_BASE, ignore_errors=True)


def main():
    cleanup_bench_containers()
    try:
        runboxd_sha = hashlib.sha256(Path(RUNBOXD).read_bytes()).hexdigest()
        exec_bin = Path("/usr/local/bin/runbox-exec")
        exec_sha = hashlib.sha256(exec_bin.read_bytes()).hexdigest() if exec_bin.exists() else None
        payload = {
            "utc": datetime.datetime.now(datetime.timezone.utc).isoformat(),
            "version": "0.5.0",
            "kernel": platform.release(),
            "arch": platform.machine(),
            "image": IMAGE,
            "runboxd_sha256": runboxd_sha,
            "runbox_exec_sha256": exec_sha,
            "dual_channel": experiment_dual_channel(),
            "three_tiers": experiment_three_tiers(),
            "sqlite_cluster_and_migration": experiment_sqlite_primary_and_migration(),
        }
        print(json.dumps(payload, indent=2))
    finally:
        cleanup_bench_containers()


if __name__ == "__main__":
    main()
