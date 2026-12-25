"""Run in a dedicated process with the test cluster's ephemeral CA."""

import asyncio
import os
from concurrent.futures import ThreadPoolExecutor

from runbox import AdminClient, Client
from test_sdks import verify_mcp


with AdminClient(os.environ["RUNBOX_ADMIN_URL"], os.environ["RUNBOX_ADMIN_TOKEN"]) as admin:
    assert len(admin.list_nodes()) >= 2 and admin.get_join()["enabled"]

with Client(os.environ["RUNBOX_URL"], os.environ["RUNBOX_TOKEN"], "alice",
            namespace="acme", timeout=15, cluster=True) as client:
    with ThreadPoolExecutor(12) as pool:
        list(pool.map(lambda i: client.upload(f"python/{i}", b"python"), range(12)))
    assert client.resolve()["endpoint"] == os.environ["WORKER_URL"]
    assert client.exec("cat python/0")["stdout"] == "python"
    assert b"".join(client.iter_path("python/0")) == b"python"
    client.write_text("code/a.py", "modern\n")
    with client.terminal("exit 7") as terminal:
        while True:
            event = terminal.receive(timeout=5)
            if event["type"] == "exit":
                assert event["result"]["exit_code"] == 7
                break
    asyncio.run(verify_mcp(client))
    job = client.start_job("sleep 30")
    with AdminClient(os.environ["RUNBOX_ADMIN_URL"], os.environ["RUNBOX_ADMIN_TOKEN"]) as admin:
        tasks = admin.list_tasks("acme")
        task = next(row for row in tasks if row["job_id"] == job["id"])
        assert task["node_id"] == client.resolve()["node_id"]
        assert admin.stop_task(task["id"])["status"] == "canceled"
        assert admin.overview("acme")["running_jobs"] == 0
        key = task["identity_hash"]
        assert admin.get_policy()["scope"] == "default"
        admin.update_policy({"max_upload_bytes": 7}, namespace="acme")
        assert admin.get_policy(identity_hash=key)["effective"]["max_upload_bytes"] == 7
        admin.update_policy({"max_upload_bytes": None}, namespace="acme")
