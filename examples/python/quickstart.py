"""Write a program, run it and read its output in the same workspace."""
import os

from runbox import Client

with Client(
    os.getenv("RUNBOX_URL", "http://127.0.0.1:8099"),
    token=os.environ["RUNBOX_TOKEN"],
    identity=os.getenv("RUNBOX_IDENTITY", "runbox-demo"),
    namespace=os.getenv("RUNBOX_NAMESPACE", ""),
) as client:
    client.write_text("answer.py", "print(6 * 7)\n")
    result = client.exec("python3 answer.py > answer.txt", timeout=30)
    if result["exit_code"] != 0:
        raise SystemExit(result["stdout"] or "answer.py failed")
    print(client.read_text("answer.txt")["content"].strip())
