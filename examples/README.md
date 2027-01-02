# Run the same task four ways

Each example writes `answer.py` in a Linux workspace, runs it and reads
`answer.txt` in a separate request. The expected result is `42`. Only the client
runs on your machine. Runbox supplies Python inside the sandbox.

## Setup

Install [Runbox](../README.md#install-on-the-host). In Admin, issue a
`group_runner` token scoped to one test group. Provide it to the examples as
`RUNBOX_TOKEN` through your backend environment. Keep this value out of source
control, browser code and screenshots.

| Variable | Default | Meaning |
| --- | --- | --- |
| `RUNBOX_TOKEN` | Required | Authorization for a single test group |
| `RUNBOX_URL` | `http://127.0.0.1:8099` | Use `http://127.0.0.1:38099` for the optional WSL2 install |
| `RUNBOX_IDENTITY` | `runbox-demo` | Use a disposable identity. The examples overwrite both files. |
| `RUNBOX_NAMESPACE` | Empty | Optional tenant name |

## Pick one client

Run commands from the repository root. Use a virtual environment for Python.
Run the examples sequentially if they share a workspace.

| Example | Install or build | Run |
| --- | --- | --- |
| [Python](python/quickstart.py) | `python -m pip install ./sdk/python` | `python examples/python/quickstart.py` |
| [Node.js](node/quickstart.mjs) | `npm --prefix sdk/node ci && npm --prefix sdk/node run build` | `node examples/node/quickstart.mjs` |
| [Go](go/main.go) | Go 1.26 | `go run ./examples/go` |
| [HTTP](curl.sh) | Bash, curl and Python 3 as `python` for JSON parsing | `bash examples/curl.sh` |

The Node.js example imports the SDK built from this checkout. In an application,
install [the npm package](../sdk/node/README.md) and import `Client` from
`runbox-sdk`. See [all SDK installation commands](../sdk/README.md).

## Inspect the result

Open the workspace in Admin and look for `answer.py` and `answer.txt` at its
root. Switch to another identity or namespace to see a different workspace.
For a low-level HTTP walkthrough, [runbox_client.py](python/runbox_client.py)
also demonstrates upload, download and listing with the Python standard library.
