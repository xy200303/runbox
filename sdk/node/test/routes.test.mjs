import assert from 'node:assert/strict'
import test from 'node:test'
import { Client } from '../dist/index.js'

const options = { baseUrl: 'https://control.test', token: 'business', identity: 'alice', namespace: 'a', cluster: true }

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
