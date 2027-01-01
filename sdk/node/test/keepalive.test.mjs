import assert from 'node:assert/strict'
import test from 'node:test'

import { Client, RunboxError } from '../dist/index.js'

function keepAliveFetch(body) {
  return async () => new Response(body, { status: 200, headers: { 'Content-Type': 'application/json' } })
}

test('exec ignores keep-alive newlines before the result', async () => {
  const client = new Client({ baseUrl: 'http://runbox.test', token: 'business', identity: 'alice',
    fetch: keepAliveFetch('\n\n{"exit_code":3,"stdout":"ok","files":[],"queue_ms":0}') })
  const result = await client.exec('true')
  assert.equal(result.exit_code, 3)
})

test('exec throws a failure reported after the status was committed', async () => {
  const client = new Client({ baseUrl: 'http://runbox.test', token: 'business', identity: 'alice',
    fetch: keepAliveFetch('\n{"error":{"code":"timeout","message":"command timed out"},"status":409}') })
  await assert.rejects(client.exec('sleep 9'), (error) => {
    assert.ok(error instanceof RunboxError)
    assert.equal(error.status, 409)
    assert.equal(error.code, 'timeout')
    return true
  })
})

test('execStream skips heartbeat events', async () => {
  const client = new Client({ baseUrl: 'http://runbox.test', token: 'business', identity: 'alice',
    fetch: keepAliveFetch('{"type":"heartbeat"}\n{"type":"stdout","data":"hi"}\n{"type":"heartbeat"}\n{"type":"exit","result":{"exit_code":0}}\n') })
  const types = []
  for await (const event of client.execStream('echo hi')) types.push(event.type)
  assert.deepEqual(types, ['stdout', 'exit'])
})
