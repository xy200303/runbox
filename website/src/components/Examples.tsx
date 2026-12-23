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
    label: 'Go', lang: 'go', install: 'go get github.com/xy200303/runbox/sdk/go',
    code: `package main

import (
    "context"
    "fmt"
    "os"
    runbox "github.com/xy200303/runbox/sdk/go"
)

func main() {
    sandbox, err := runbox.NewClient(runbox.ClientOptions{
        BaseURL: "http://127.0.0.1:8099",
        Token: os.Getenv("RUNBOX_TOKEN"),
        Identity: runbox.NewIdentity("alice"),
    })
    if err != nil { panic(err) }
    ctx := context.Background()
    err = sandbox.WriteText(ctx, "main.py", "print(6 * 7)")
    if err != nil { panic(err) }
    r, err := sandbox.Run(ctx, runbox.ExecRequest{
        Command: "python3 main.py",
    })
    if err != nil { panic(err) }
    fmt.Print(r.Stdout) // 42
}`,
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
