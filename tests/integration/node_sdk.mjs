import assert from 'node:assert/strict'
import { AdminClient, Client } from '../../sdk/node/dist/index.js'

const client = new Client({
  baseUrl: process.env.RUNBOX_URL,
  token: process.env.RUNBOX_TOKEN,
  identity: 'node',
})

const { id: sid } = await client.createSession('node')
assert.equal((await client.session(sid)).status, 'idle')
await client.execSession(sid, 'const x=41')
assert.equal((await client.execSession(sid, 'console.log(x+1)')).stdout, '42\n')
assert.equal((await client.closeSession(sid)).status, 'closed')
assert.deepEqual(await client.sessions(), [])
await assert.rejects(client.readText('code/a.py'), err => err.status === 404)
await client.upload('node/输入 文件.txt', 'payload')
assert.equal((await client.readText('node/输入 文件.txt')).content, 'payload')
const uploaded = await client.uploadBatch([
  { path: 'x/a.txt', data: 'aaa' },
  { path: 'y/a.txt', data: 'bbb' },
])
assert.deepEqual(uploaded.map(file => file.path), ['x/a.txt', 'y/a.txt'])
assert.equal((await client.exec('cat x/a.txt y/a.txt')).stdout, 'aaabbb')
await client.writeText('sample.txt', 'hello\n')
await client.editText('sample.txt', [{ old_text: 'hello', new_text: 'edited' }])
assert.equal((await client.readText('sample.txt')).content, 'edited\n')
assert.equal((await client.exec('rg -n -- edited sample.txt')).stdout.trim(), '1:edited')
const diff = '--- a/sample.txt\n+++ b/sample.txt\n@@ -1 +1 @@\n-edited\n+done\n'
assert.equal((await client.applyPatch(diff, true)).applied, false)
assert.equal((await client.applyPatch(diff)).applied, true)
const transfer = await client.createTransfer({ method: 'PUT', path: 'new/文件', max_bytes: 4, origin: 'https://app.example' })
const upload = await fetch(process.env.RUNBOX_URL + '/v1/path?path=' + encodeURIComponent(transfer.path), {
  method: 'PUT',
  headers: { authorization: 'Bearer ' + transfer.token, 'Content-Type': 'application/octet-stream', Origin: 'https://app.example' },
  body: 'node',
})
assert.equal(upload.status, 201)
assert.equal(upload.headers.get('Access-Control-Allow-Origin'), 'https://app.example')
assert.equal((await client.readText('new/文件')).content, 'node')
const signed = await client.presign({ method: 'PUT', path: 'new/浏览器 +1', max_bytes: 4, origin: 'https://app.example' })
assert.ok(signed.startsWith(process.env.RUNBOX_URL + '/v1/path?'))
const put = () => fetch(signed, { method: 'PUT', headers: { Origin: 'https://app.example', 'Content-Type': 'application/octet-stream' }, body: 'node' })
assert.equal((await put()).status, 201)
assert.equal((await put()).status, 401)
assert.equal((await client.readText('new/浏览器 +1')).content, 'node')
const plain = await client.exec('echo check > out/probe', { skipOutputs: true })
assert.equal(plain.exit_code, 0)
assert.equal(plain.files?.length ?? 0, 0)
assert.equal((await client.readText('out/probe')).content, 'check\n')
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
const admin = new AdminClient({ baseUrl: process.env.RUNBOX_ADMIN_URL, token: process.env.RUNBOX_ADMIN_TOKEN })
const group = admin.group('default')
await group.shared.ensureDir('library/node')
await group.shared.writeText('library/node/SKILL.md', 'Node')
assert.equal(await group.shared.readText('library/node/SKILL.md'), 'Node')
await group.ensureMount({ source: 'library', target: 'skills', mode: 'children' })
assert.equal((await group.listMounts())[0].readonly, true)
assert.equal((await client.readText('skills/node/SKILL.md')).content, 'Node')
await group.deleteMount('skills')
await group.shared.remove('library')
assert.equal((await admin.openAPI()).openapi, '3.1.0')
assert.equal((await admin.previewCleanup(600)).eligible, 0)
assert.ok((await admin.overview()).node.volume.available)
assert.equal((await admin.overview('sdk')).node, undefined)
assert.ok((await admin.listNamespaces()).some(x => x.namespace === 'sdk'))
assert.ok((await admin.listIdentities({ namespace: '' })).identities.every(x => x.namespace === ''))
const history = await admin.insights({ namespace: 'sdk', window: '1h' })
assert.ok(history.completed > 0 && history.workspaces > 0 && !history.machines)
const workspace = (await admin.listIdentities({ namespace: 'sdk' })).identities[0]
assert.ok((await admin.browseWorkspace(workspace.identity_hash)).entries.length > 0)
assert.equal(await admin.readWorkspaceText(workspace.identity_hash, '目录/输入 file'), 'go')
await admin.writeWorkspaceText(workspace.identity_hash, '目录/输入 file', 'go', { namespace: 'sdk' })
assert.deepEqual(await admin.manageWorkspaceFiles(workspace.identity_hash, { action: 'create', paths: ['node.txt'] }), [{path: 'node.txt'}])
await admin.uploadWorkspaceFile(workspace.identity_hash, 'node.bin', (async function* () {
  yield Uint8Array.of(0)
  yield Uint8Array.of(255)
})())
const fileStream = await admin.downloadWorkspaceFile(workspace.identity_hash, 'node.bin')
assert.deepEqual(new Uint8Array(await new Response(fileStream).arrayBuffer()), Uint8Array.of(0, 255))
assert.ok((await admin.listTasks()).some(x => x.id === job.id))
assert.equal((await admin.getSettings()).effective.max_queue, 3)
assert.equal((await admin.updateSettings({ max_queue: null })).effective.max_queue, 0)
const grant = await admin.createToken({ purpose: 'business', permissions: ['files.read'], namespaces: ['sdk'] })
const rotated = await admin.rotateToken(grant.id)
const reader = new Client({ baseUrl: process.env.RUNBOX_URL, token: rotated.token, namespace: 'sdk', identity: 'go' })
assert.equal((await reader.readText('目录/输入 file')).content, 'go')
await admin.revokeToken(rotated.id)
await assert.rejects(reader.readText('目录/输入 file'), err => err.status === 401)
assert.ok((await admin.listTokens()).some(t => t.id === grant.id && t.revoked_at))
assert.equal((await admin.listAudit())[0].target, rotated.id)
console.log('Node execution and management SDKs passed')
