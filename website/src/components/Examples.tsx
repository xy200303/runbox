import { ServerCodeBlock } from 'fumadocs-ui/components/codeblock.rsc'
import { Tab, Tabs } from 'fumadocs-ui/components/tabs'

const snippets = [
  {
    label: 'Python', lang: 'python', install: 'python -m pip install runbox-sdk',
    code: `import os
from runbox import Client

sandbox = Client(
    base_url="http://127.0.0.1:8099",
    token=os.environ["RUNBOX_TOKEN"],
    identity="alice",
)
sandbox.write_text("main.py", "print(6 * 7)")
result = sandbox.exec("python3 main.py")
print(result["stdout"])  # 42`,
  },
  {
    label: 'Node.js', lang: 'js', install: 'npm install runbox-sdk',
    code: `import { Client } from 'runbox-sdk'

const sandbox = new Client({
  baseUrl: 'http://127.0.0.1:8099',
  token: process.env.RUNBOX_TOKEN,
  identity: 'alice',
})

await sandbox.writeText('main.py', 'print(6 * 7)')
const result = await sandbox.exec('python3 main.py')
console.log(result.stdout) // 42`,
  },
  {
    label: 'Go', lang: 'go', install: 'go get github.com/xy200303/runbox/sdk/go@latest',
    code: `package main

import (
    "context"
    "fmt"
    "os"
    "github.com/xy200303/runbox/sdk/go/runbox"
)

func main() {
    sandbox, err := runbox.NewClient(runbox.ClientOptions{
        BaseURL:  "http://127.0.0.1:8099",
        Token:    os.Getenv("RUNBOX_TOKEN"),
        Identity: runbox.NewIdentity("alice"),
    })
    if err != nil { panic(err) }
    ctx := context.Background()
    if err := sandbox.WriteText(ctx, "main.py", "print(6 * 7)"); err != nil {
        panic(err)
    }
    r, err := sandbox.Run(ctx, runbox.ExecRequest{Command: "python3 main.py"})
    if err != nil { panic(err) }
    fmt.Print(r.Stdout) // 42
}`,
  },
  {
    label: 'cURL', lang: 'bash', install: 'export RUNBOX_TOKEN="$(sudo runbox token --raw)"',
    code: `curl -fsS "http://127.0.0.1:8099/v1/text?path=main.py" \\
  -X PUT -H "Authorization: Bearer $RUNBOX_TOKEN" \\
  -H "X-Runbox-Identity: alice" \\
  -H "Content-Type: text/plain; charset=utf-8" \\
  --data-binary 'print(6 * 7)'

curl -fsS http://127.0.0.1:8099/v1/exec \\
  -H "Authorization: Bearer $RUNBOX_TOKEN" \\
  -H "X-Runbox-Identity: alice" \\
  -H "Content-Type: application/json" \\
  -d '{"command":"python3 main.py"}'`,
  },
]

export function Examples() {
  return (
    <Tabs items={snippets.map(s => s.label)} groupId="runbox-sdk" persist className="rb-examples">
      {snippets.map(({ label, lang, install, code }) => (
        <Tab key={label} value={label}>
          <ServerCodeBlock code={install} lang="bash" />
          <ServerCodeBlock code={code} lang={lang} />
        </Tab>
      ))}
    </Tabs>
  )
}
