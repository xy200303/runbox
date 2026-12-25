"""Run inside an isolated Linux test image with an empty, disposable /tmp."""
import datetime
import hashlib
import json
import platform
import math
import statistics

from report_probe import Client, require, runner

SIZES = [100, 10_000, 100_000, 300_000]


def measure(rounds=100):
    clients = {}
    records = {}
    with runner(4):
        for count in SIZES:
            client = Client(f"scale-{count}")
            clients[count] = client
            client.run("mkdir src && python3 -c 'for i in range(" + str(count)
                       + "): open(\"src/%d\" % i, \"wb\").close()'")
            actual = client.run("find src -type f | wc -l")[0]
            require(int(actual) == count, "source file count")
            outputs = int(client.run("find out -type f | wc -l")[0])
            records[count] = {"out_files": outputs, "exec_ms": [], "write_ms": []}
        for index in range(-5, rounds):
            # Rotate the first identity to avoid giving one size the same slot.
            first = index % len(SIZES)
            for count in SIZES[first:] + SIZES[:first]:
                client = clients[count]
                output, exec_ms = client.run("printf ok")
                require(output == "ok", "short command failed")
                _, write_ms = client.ok("PUT", "/v1/path?path=target", b"data",
                                        {"Content-Type": "application/octet-stream"},
                                        statuses=(200, 201))
                if index >= 0:
                    records[count]["exec_ms"].append(exec_ms)
                    records[count]["write_ms"].append(write_ms)
        for row in records.values():
            for field in ("exec_ms", "write_ms"):
                data = sorted(row[field])
                row[field + "_percentiles"] = {
                    "p50": statistics.median(data), "p95": data[math.ceil(.95 * rounds) - 1],
                    "p99": data[math.ceil(.99 * rounds) - 1],
                }
    with open("/usr/local/bin/runboxd", "rb") as binary:
        sha256 = hashlib.file_digest(binary, "sha256").hexdigest()
    return {"utc": datetime.datetime.now(datetime.timezone.utc).isoformat(),
            "binary_sha256": sha256, "kernel": platform.release(), "arch": platform.machine(),
            "operation": "printf ok and PUT /v1/path?path=target (4 bytes)",
            "transport": "HTTP/1.1 loopback, persistent connections",
            "warmups": 5, "rounds": rounds, "slots": 4, "results": records}


if __name__ == "__main__":
    print(json.dumps(measure(), ensure_ascii=False, indent=2))
