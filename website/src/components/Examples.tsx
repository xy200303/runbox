import { ServerCodeBlock } from 'fumadocs-ui/components/codeblock.rsc'
import { Tab, Tabs } from 'fumadocs-ui/components/tabs'

const snippets = [
  {
    label: 'Python', lang: 'python', install: 'python -m pip install runbox-sdk',
    code: `import os
from runbox import Client, Identity

client = Client(
    "http://127.0.0.1:8099",
    api_key=os.environ["RUNBOX_API_KEY"],
    identity=Identity(token="alice"),
)
client.write_text("main.py", "print(6 * 7)")
result = client.exec("python3 main.py")
print(result["stdout"])  # 42`,
  },
  {
    label: 'Node.js', lang: 'js', install: 'npm install runbox-sdk',
    code: `import { Client } from 'runbox-sdk'

const client = new Client({
  baseUrl: 'http://127.0.0.1:8099',
  apiKey: process.env.RUNBOX_API_KEY,
  identity: { token: 'alice' },
})

await client.writeText('main.py', 'print(6 * 7)')
const result = await client.exec('python3 main.py')
console.log(result.stdout) // 42`,
  },
  {
    label: 'Go', lang: 'go', install: 'go get github.com/xy200303/runbox/sdk/go',
    code: `package main

import (
    "context"
    "fmt"
    "os"
    sandbox "github.com/xy200303/runbox/sdk/go"
)

func main() {
    c, err := sandbox.NewClient(sandbox.ClientOptions{
        BaseURL: "http://127.0.0.1:8099",
        APIKey: os.Getenv("RUNBOX_API_KEY"),
        Identity: sandbox.TokenIdentity("alice"),
    })
    if err != nil { panic(err) }
    ctx := context.Background()
    err = c.WriteText(ctx, "main.py", "print(6 * 7)")
    if err != nil { panic(err) }
    r, err := c.Run(ctx, sandbox.ExecRequest{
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
