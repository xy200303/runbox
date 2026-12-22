import assert from 'node:assert/strict'
import { AdminClient, Client } from '../../sdk/node/dist/index.js'

const admin = new AdminClient({ baseUrl: process.env.RUNBOX_ADMIN_URL, token: process.env.RUNBOX_ADMIN_TOKEN })
assert.equal((await admin.listNodes()).length, 2)
assert.ok((await admin.getJoin()).enabled)

const client = new Client({
  baseUrl: process.env.RUNBOX_URL, token: process.env.RUNBOX_TOKEN,
  identity: 'alice', namespace: 'acme', cluster: true,
})
await Promise.all(Array.from({ length: 12 }, (_, i) => client.upload('node/' + i, 'node')))
assert.equal((await client.resolve()).endpoint, process.env.WORKER_URL)
assert.equal((await client.exec('cat node/0')).stdout, 'node')
const events = []
for await (const e of client.execStream('echo stream')) events.push(e)
assert.equal(events[0].data, 'stream\n')
const terminal = await client.openTerminal({ command: 'exit 7' })
try {
  for (;;) {
    const event = await terminal.receive()
    if (event.type === 'exit') {
      assert.equal(event.result.exit_code, 7)
      break
    }
  }
} finally {
  terminal.close()
}
const mcp = await client.connectMCP()
try {
  const result = await mcp.callTool({ name: 'read_file', arguments: { path: 'node/0' } })
  assert.equal(result.structuredContent.content, 'node')
} finally {
  await mcp.close()
}
const job = await client.startJob('sleep 30')
const task = (await admin.listTasks('acme')).find(row => row.job_id === job.id)
assert.equal(task.node_id, (await client.resolve()).node_id)
assert.equal((await admin.stopTask(task.id)).status, 'canceled')
assert.equal((await admin.overview('acme')).running_jobs, 0)
assert.equal((await admin.getPolicy()).scope, 'default')
await admin.updatePolicy({ namespace: 'acme' }, { max_upload_bytes: 7 })
assert.equal((await admin.getPolicy({ identityHash: task.identity_hash })).effective.max_upload_bytes, 7)
await admin.updatePolicy({ namespace: 'acme' }, { max_upload_bytes: null })
