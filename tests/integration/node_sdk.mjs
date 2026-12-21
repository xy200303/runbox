import assert from 'node:assert/strict'
import { Client } from '../../sdk/node/dist/index.js'

const client = new Client({
  baseUrl: process.env.RUNBOX_URL,
  apiKey: process.env.RUNBOX_API_KEY,
  identity: { token: 'node' },
})

await assert.rejects(client.readText('code/a.py'), err => err.status === 404)
await client.writeText('sample.txt', 'hello\n')
await client.editText('sample.txt', [{ old_text: 'hello', new_text: 'edited' }])
assert.equal((await client.readText('sample.txt')).content, 'edited\n')
assert.equal((await client.exec('rg -n -- edited sample.txt')).stdout.trim(), '1:edited')
const diff = '--- a/sample.txt\n+++ b/sample.txt\n@@ -1 +1 @@\n-edited\n+done\n'
assert.equal((await client.applyPatch(diff, true)).applied, false)
assert.equal((await client.applyPatch(diff)).applied, true)
const job = await client.startJob('echo running; sleep 8')
assert.equal((await client.jobs())[0].id, job.id)
assert.equal((await client.job(job.id)).status, 'running')
assert.equal((await client.jobOutput(job.id, { wait_ms: 2000 })).output, 'running\n')
assert.equal((await client.stopJob(job.id)).status, 'canceled')
const events = []
for await (const e of client.execStream('echo stream; exit 4')) events.push(e)
assert.equal(events[0].data, 'stream\n')
assert.equal(events.at(-1).result.exit_code, 4)
const terminal = await client.openTerminal({ command: 'exec /bin/sh -i' })
try {
  terminal.send({ type: 'resize', rows: 27, cols: 81 })
  terminal.send({ type: 'input', data: 'stty size; exit 3\n' })
  let output = ''
  while (true) {
    const event = await terminal.receive()
    if (event.type === 'exit') {
      assert.equal(event.result.exit_code, 3)
      assert.match(output, /27 81/)
      break
    }
    output += event.data
  }
} finally {
  terminal.close()
}
const mcp = await client.connectMCP()
try {
  const tools = await mcp.listTools()
  assert.ok(tools.tools.some(t => t.name === 'read_file'))
  const call = await mcp.callTool({ name: 'read_file', arguments: { path: 'sample.txt' } })
  assert.equal(call.structuredContent.content, 'done\n')
  const result = await mcp.callTool({
    name: 'execute_command', arguments: { command: 'rg -n -- done sample.txt' },
  })
  assert.equal(result.structuredContent.exit_code, 0)
  assert.equal(result.structuredContent.stdout.trim(), '1:done')
} finally {
  await mcp.close()
}
console.log('Node SDK passed')
