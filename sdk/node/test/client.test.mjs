import assert from 'node:assert/strict'
import { createServer } from 'node:http'
import { mkdtemp, readFile, rm, writeFile } from 'node:fs/promises'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { PassThrough } from 'node:stream'
import { Readable } from 'node:stream'
import test from 'node:test'

import { AdminClient, Client, RunboxError, canonicalKey, identityHeaders } from '../dist/index.js'

async function startServer() {
  const requests = []
  const server = createServer(async (request, response) => {
    const chunks = []
    for await (const chunk of request) chunks.push(chunk)
    const body = Buffer.concat(chunks)
    requests.push({ method: request.method, url: request.url, headers: request.headers, body })

    if (request.url === '/v1/exec') {
      response.writeHead(200, { 'Content-Type': 'application/json' })
      response.end(JSON.stringify({ exit_code: 0, stdout: 'ok', files: [] }))
      return
    }
    if (request.method === 'PUT' || request.url === '/v1/files/batch') {
      response.writeHead(200, { 'Content-Type': 'application/json' })
      response.end(JSON.stringify({ path: 'files/a.txt', name: 'a.txt', size: 3, files: [{ path: 'files/a.txt', name: 'a.txt', size: 3 }] }))
      return
    }
    if (request.url.startsWith('/v1/path')) {
      if (request.url.includes('missing')) {
        response.writeHead(404, { 'Content-Type': 'application/json' })
        response.end(JSON.stringify({ code: 'not_found', message: 'not found' }))
        return
      }
      response.writeHead(200, { 'Content-Type': 'application/octet-stream' })
      response.end('path-data')
      return
    }
    if (request.url.startsWith('/v1/archive')) {
      response.writeHead(200, { 'Content-Type': 'application/x-tar' })
      response.end('tar-data')
      return
    }
    if (request.url === '/metrics') {
      response.writeHead(200, { 'Content-Type': 'text/plain' })
      response.end('runbox_uptime_seconds 1\n')
      return
    }
    if (request.url === '/ready') {
      response.writeHead(200, { 'Content-Type': 'application/json' })
      response.end(JSON.stringify({ status: 'ready' }))
      return
    }
    response.writeHead(404, { 'Content-Type': 'application/json' })
    response.end(JSON.stringify({ code: 'not_found', message: 'not found' }))
  })
  await new Promise((resolve) => server.listen(0, '127.0.0.1', resolve))
  const { port } = server.address()
  return { server, requests, baseUrl: `http://127.0.0.1:${port}` }
}

test('identity headers', () => {
  assert.deepEqual(identityHeaders({ identity: 'alice' }), { 'X-Runbox-Identity': 'alice' })
  assert.deepEqual(identityHeaders({ namespace: 'team-a', identity: 'user-42' }), {
    'X-Runbox-Namespace': 'team-a',
    'X-Runbox-Identity': 'user-42',
  })
  assert.deepEqual(identityHeaders({ group: 'uni-agent', namespace: 'team-a', identity: 'user-42' }), {
    'X-Runbox-Group': 'uni-agent',
    'X-Runbox-Namespace': 'team-a',
    'X-Runbox-Identity': 'user-42',
  })
  assert.equal(
    canonicalKey({ group: 'default', namespace: 'company-a', identity: 'alice' }),
    '47219734f1e98932d772e12386deb0aee2fcb36b87a00b4cf0e4e874b3ecd0fe',
  )
  assert.notEqual(
    canonicalKey({ group: 'uni-agent', namespace: 'company-a', identity: 'alice' }),
    '47219734f1e98932d772e12386deb0aee2fcb36b87a00b4cf0e4e874b3ecd0fe',
  )
  assert.throws(() => identityHeaders({ identity: 'a b' }))
  assert.throws(() => identityHeaders({ identity: 'alice', group: 'bad/group' }))
})

test('exec sends auth, group, identity, and secrets', async () => {
  const { server, requests, baseUrl } = await startServer()
  try {
    const client = new Client({
      baseUrl,
      token: 'rb_a81f02c9_secret',
      group: 'uni-agent',
      namespace: 'team-a',
      identity: 'user-42',
    })
    const result = await client.exec('echo hello', { secrets: { API_KEY: 'sk-123456' } })
    assert.equal(result.stdout, 'ok')
    assert.equal(requests[0].headers.authorization, 'Bearer rb_a81f02c9_secret')
    assert.equal(requests[0].headers['x-runbox-group'], 'uni-agent')
    assert.equal(requests[0].headers['x-runbox-namespace'], 'team-a')
    assert.equal(requests[0].headers['x-runbox-identity'], 'user-42')
    assert.deepEqual(JSON.parse(requests[0].body.toString()).secrets, { API_KEY: 'sk-123456' })
  } finally {
    server.close()
  }
})

test('batch upload sends file content', async () => {
  const { server, requests, baseUrl } = await startServer()
  const directory = await mkdtemp(join(tmpdir(), 'runbox-node-'))
  try {
    const path = join(directory, 'a.txt')
    await writeFile(path, 'aaa')
    const client = new Client({ baseUrl, token: 'test-key', identity: 'alice' })
    const uploaded = await client.uploadBatch([{ path: 'files/a.txt', localPath: path }])
    assert.equal(uploaded[0].path, 'files/a.txt')
    assert.match(requests[0].body.toString(), /name="manifest"/)
    assert.match(requests[0].body.toString(), /aaa/)
  } finally {
    await rm(directory, { recursive: true, force: true })
    server.close()
  }
})

test('uploadStream forwards a request body without buffering it', async () => {
  const { server, requests, baseUrl } = await startServer()
  try {
    const client = new Client({ baseUrl, token: 'test-key', identity: 'alice' })
    const uploaded = await client.uploadStream(
      'report.csv',
      Readable.from([Buffer.from('forwarded-'), Buffer.from('bytes')]),
    )
    assert.equal(uploaded.path, 'files/a.txt')
    const request = requests[0]
    assert.equal(request.method, 'PUT')
    assert.equal(request.url, '/v1/path?path=report.csv')
    assert.equal(request.headers['transfer-encoding'], 'chunked')
    assert.equal(request.headers['content-length'], undefined)
    const body = request.body.toString()
    assert.equal(request.headers['content-type'], 'application/octet-stream')
    assert.equal(body, 'forwarded-bytes')
  } finally {
    server.close()
  }
})

test('exec forwards an attachment stream', async () => {
  const { server, requests, baseUrl } = await startServer()
  try {
    const client = new Client({ baseUrl, token: 'test-key', identity: 'alice' })
    await client.exec('cat files/input.txt', {
      files: [{ path: 'files/input.txt', stream: Readable.from(['stream-body']) }],
    })
    const body = requests[0].body.toString()
    assert.match(body, /name="command"/)
    assert.match(body, /stream-body/)
  } finally {
    server.close()
  }
})

test('download path and archive', async () => {
  const { server, baseUrl } = await startServer()
  const directory = await mkdtemp(join(tmpdir(), 'runbox-node-'))
  try {
    const client = new Client({ baseUrl, token: 'test-key', identity: 'alice' })
    const pathFile = join(directory, 'path.bin')
    const archiveFile = join(directory, 'archive.tar')
    await client.downloadPath('out/report.txt', pathFile)
    await client.downloadArchive(['out'], archiveFile)
    assert.equal((await readFile(pathFile)).toString(), 'path-data')
    assert.equal((await readFile(archiveFile)).toString(), 'tar-data')
    await assert.rejects(
      client.downloadPath('missing', join(directory, 'missing.bin')),
      (error) => error instanceof RunboxError && error.code === 'not_found',
    )
  } finally {
    await rm(directory, { recursive: true, force: true })
    server.close()
  }
})

test('downloadPathTo pipes into an open writable', async () => {
  const { server, baseUrl } = await startServer()
  try {
    const client = new Client({ baseUrl, token: 'test-key', identity: 'alice' })
    const sink = new PassThrough()
    const chunks = []
    sink.on('data', (chunk) => chunks.push(chunk))
    await client.downloadPathTo('out/report.txt', sink)
    assert.equal(Buffer.concat(chunks).toString(), 'path-data')
  } finally {
    server.close()
  }
})

test('openArchive streams and metrics works', async () => {
  const { server, baseUrl } = await startServer()
  try {
    const client = new Client({ baseUrl, token: 'test-key', identity: 'alice' })
    const archive = await client.openArchive(['out'])
    const chunks = []
    for await (const chunk of archive) chunks.push(chunk)
    assert.equal(Buffer.concat(chunks).toString(), 'tar-data')
    assert.match(await client.metrics(), /runbox_uptime_seconds/)
    assert.equal((await client.waitReady(2000, 100)).status, 'ready')
  } finally {
    server.close()
  }
})

test('openPathStream forwards the range and returns metadata', async () => {
  let gotRange = null
  const server = createServer((request, response) => {
    gotRange = request.headers.range ?? null
    response.writeHead(206, {
      'Content-Type': 'application/pdf',
      'Content-Length': '4',
      'Content-Disposition': 'attachment; filename="report.pdf"',
    })
    response.end('part')
  })
  await new Promise((resolve) => server.listen(0, resolve))
  const { port } = server.address()
  try {
    const client = new Client({
      baseUrl: `http://127.0.0.1:${port}`,
      token: 'test-key',
      identity: 'alice',
    })
    const { stream, size, contentType, name } = await client.openPathStream('out/report.pdf', {
      range: 'bytes=0-3',
    })
    const chunks = []
    for await (const chunk of stream) chunks.push(chunk)
    assert.equal(Buffer.concat(chunks).toString(), 'part')
    assert.equal(gotRange, 'bytes=0-3')
    assert.equal(size, 4)
    assert.equal(contentType, 'application/pdf')
    assert.equal(name, 'report.pdf')
  } finally {
    server.close()
  }
})

test('canonical keys match the service for unscoped and tenant identities', () => {
  assert.equal(canonicalKey({ identity: 'alice' }), '2bd806c97f0e00af1a1fc3328fa763a9269723c8db8fac4f93af71db186d6e90')
  assert.equal(canonicalKey({ identity: 'alice', namespace: 'company-a' }), '47219734f1e98932d772e12386deb0aee2fcb36b87a00b4cf0e4e874b3ecd0fe')
  assert.equal(canonicalKey({ identity: 'alice', namespace: 'company-b' }), '5dea543f1043e2684db76f60a27f47ddd5ae656cabf3c2f8667891ea945a26b9')
  for (const namespace of ['', '.', '..', 'a/b', 'x ', 'x'.repeat(129)]) {
    assert.throws(() => identityHeaders({ identity: 'alice', namespace }))
  }
  for (const identity of ['', ' alice', 'x y', '名字', 'x'.repeat(257)]) {
    assert.throws(() => identityHeaders({ identity }))
  }
})

test('admin client separates credentials and never follows redirects', async () => {
  let calls = 0
  const client = new AdminClient({
    baseUrl: 'https://admin.example.test',
    token: 'admin',
    fetch: async (url, init) => {
      calls++
      assert.equal(url, 'https://admin.example.test/admin/v1/tokens')
      assert.equal(init.headers.get('Authorization'), 'Bearer admin')
      assert.equal(init.headers.has('X-Runbox-Identity'), false)
      assert.equal(init.redirect, 'error')
      return Response.json({ tokens: [] })
    },
  })
  assert.deepEqual(await client.listTokens(), [])
  assert.throws(() => client.revokeToken('tok_/../tokens'), /invalid token id/)
  assert.equal(calls, 1)
  assert.equal(client.exec, undefined)
})
