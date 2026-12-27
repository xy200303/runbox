import { readFileSync } from 'node:fs'
import assert from 'node:assert/strict'
import test from 'node:test'
import { Client } from '../dist/index.js'

const options = { baseUrl: 'https://control.test', token: 'business', identity: 'alice', namespace: 'a', cluster: true }

test('auto-discovery and route lookups are shared by concurrent client views', async () => {
  let probes = 0, resolutions = 0, writes = 0
  const client = new Client({
    baseUrl: options.baseUrl, token: options.token, identity: 'alice', namespace: 'ns',
    fetch: async (url, { method, headers }) => {
      if (url === 'https://control.test/v1/capabilities') {
        probes++
        assert.equal(method, 'GET')
        assert.equal(headers.get('Authorization'), 'Bearer business')
        return Response.json({ role: 'server', features: { routes: true } })
      }
      if (url === 'https://control.test/v1/routes/resolve') {
        resolutions++
        assert.equal(headers.get('X-Runbox-Group'), 'team')
        assert.equal(headers.get('Authorization'), 'Bearer business')
        return Response.json({ node_id: 'n', endpoint: 'https://node.test', access_token: 'short', expires_in: 900 })
      }
      assert.ok(url.startsWith('https://node.test/v1/text?'))
      assert.equal(headers.get('Authorization'), 'Bearer short')
      for (const name of ['Identity', 'Namespace', 'Group']) assert.equal(headers.has('X-Runbox-' + name), false)
      writes++
      return new Response(null, { status: 204 })
    },
  })
  await Promise.all(Array.from({ length: 12 }, (_, i) => client.withGroup('team').writeText('x' + i, 'ok')))
  assert.deepEqual([probes, resolutions, writes], [1, 1, 12])
})

test('failed discovery does not send writes or poison the standalone cache', async () => {
  let probes = 0, writes = 0
  const client = new Client({
    baseUrl: options.baseUrl, token: options.token, identity: 'alice', isolation: 'dedicated',
    fetch: async (url, { headers }) => {
      if (url === 'https://control.test/v1/capabilities') {
        if (++probes === 1) return Response.json({}, { status: 503 })
        return Response.json({ role: 'server', features: {} })
      }
      assert.equal(url, 'https://control.test/v1/transfers')
      assert.equal(headers.get('X-Runbox-Isolation'), 'dedicated')
      writes++
      return Response.json({ url: '/v1/path?sig=abc' })
    },
  })
  const req = { method: 'PUT', path: 'x', max_bytes: 1 }
  await assert.rejects(client.presign(req), { status: 503 })
  assert.equal(writes, 0)
  for (let i = 0; i < 2; i++) assert.equal(await client.presign(req), 'https://control.test/v1/path?sig=abc')
  assert.deepEqual([probes, writes], [2, 2])
})

test('legacy servers, explicit capability refresh, and opting out', async () => {
  let probes = 0
  const fetch = async (url) => {
    if (url === 'https://control.test/v1/capabilities') {
      if (++probes === 1) return new Response(null, { status: 404 })
      return Response.json({ features: { routes: true } })
    }
    if (url === 'https://control.test/v1/routes/resolve') {
      return Response.json({ node_id: 'n', endpoint: 'https://node.test', access_token: 'short', expires_in: 900 })
    }
    assert.ok(url.startsWith('https://control.test/v1/text?'))
    return Response.json({ content: 'local' })
  }
  const client = new Client({ ...options, cluster: undefined, fetch })
  assert.equal((await client.readText('x')).content, 'local')
  await client.capabilities()
  assert.equal((await client.resolve()).node_id, 'n')
  await new Client({ ...options, cluster: false, fetch }).readText('x')
  assert.equal(probes, 2)
})

test('refresh reads once, isolate tenants, never replay a mutation', async () => {
  let resolutions = 0, reads = 0, mutations = 0
  const client = new Client({ ...options, fetch: async (url, init) => {
    assert.equal(init.redirect, 'error')
    const headers = init.headers
    if (url === 'https://control.test/v1/routes/resolve') {
      assert.equal(headers.get('Authorization'), 'Bearer business')
      assert.equal(headers.get('X-Runbox-Identity'), 'alice')
      return Response.json({ endpoint: 'https://node.test', node_id: 'node',
        expires_in: 900, access_token: 'worker-' + ++resolutions })
    }
    assert.ok(url.startsWith('https://node.test/'))
    assert.equal(headers.has('X-Runbox-Namespace'), false)
    assert.equal(headers.has('X-Runbox-Identity'), false)
    assert.match(headers.get('Authorization'), /^Bearer worker-/)
    if (init.method === 'GET') {
      if (++reads === 1) return Response.json({}, { status: 401 })
      return Response.json({ content: 'ok' })
    }
    mutations++
    throw new Error('response lost')
  } })
  assert.equal((await client.readText('x')).content, 'ok')
  assert.equal(reads, 2)
  await client.resolve({ identity: 'alice' })
  await client.resolve({ identity: 'alice', namespace: 'b' })
  await client.resolve()
  assert.equal(resolutions, 4)
  await assert.rejects(client.exec('echo ok'), /response lost/)
  await assert.rejects(client.writeText('x', 'ok'), /response lost/)
  assert.equal(mutations, 2)
})

test('reject unsafe routes', async () => {
  for (const endpoint of ['http://node.test', 'https://other@node.test', 'https://node.test/path',
    'https://node.test?next=1', 'https://control.test']) {
    const client = new Client({ ...options, fetch: async () =>
      Response.json({ endpoint, node_id: 'node', expires_in: 900, access_token: 'worker' }) })
    await assert.rejects(client.resolve())
  }
})

test('accept primary origin and bypass cache on stateless one-shot routes', async () => {
  let resolves = 0
  const client = new Client({
    ...options,
    fetch: async (url, init) => {
      assert.equal(url, 'https://control.test/v1/routes/resolve')
      const body = init.body ? JSON.parse(init.body) : {}
      const n = ++resolves
      return Response.json({
        endpoint: 'https://control.test',
        node_id: 'node_primary_0123456789ab',
        isolation: body.isolation ?? 'shared',
        one_shot: Boolean(body.stateless || body.isolation === 'ephemeral'),
        stateless: Boolean(body.stateless),
        expires_in: 900,
        access_token: 'tok-' + n,
      })
    },
  })
  const dedicated = client.withIsolation('dedicated')
  const r1 = await dedicated.resolve()
  const r2 = await dedicated.resolve()
  assert.equal(r1.access_token, r2.access_token)
  assert.equal(resolves, 1)

  const stateless = client.withIsolation('ephemeral', { stateless: true })
  const s1 = await stateless.resolve()
  const s2 = await stateless.resolve()
  assert.notEqual(s1.access_token, s2.access_token)
  assert.equal(resolves, 3)
})

for (const sample of JSON.parse(readFileSync(new URL('../../testdata/routes.json', import.meta.url), 'utf8'))) {
  test('concurrent route contract: ' + sample.name, async () => {
    let calls = 0
    const client = new Client({
      ...options, ...sample.request,
      fetch: async (url, { body }) => {
        assert.equal(url, 'https://control.test/v1/routes/resolve')
        assert.deepEqual(body ? JSON.parse(body) : {}, sample.request)
        const id = ++calls
        await new Promise((resolve) => setTimeout(resolve, 30))
        return Response.json({ endpoint: 'https://worker.test', node_id: 'worker',
          access_token: 'token-' + id, expires_in: 900, ...sample.response })
      },
    })
    const results = await Promise.all(Array.from({ length: 8 }, () => client.resolve()))
    assert.equal(new Set(results.map((r) => r.access_token)).size, sample.count)
    assert.equal(calls, sample.count)
  })
}
