"""Compare shared and independent identities via the same HTTP probe."""
import argparse
import datetime
import hashlib
import json

from report_probe import RESULT, runner, workers


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("--clients", type=int, default=8)
    parser.add_argument("--compare-outputs", action="store_true")
    args = parser.parse_args()
    with runner(0):
        for shared in (True, False):
            workers(0, args.clients, shared)
            if args.compare_outputs:
                workers(0, args.clients, shared, skip_outputs=True)
    with open("/usr/local/bin/runboxd", "rb") as binary:
        sha = hashlib.file_digest(binary, "sha256").hexdigest()
    print(json.dumps({
        "binary_sha256": sha,
        "utc": datetime.datetime.now(datetime.timezone.utc).isoformat(),
        "trials": RESULT["concurrency"],
    }, indent=2))
