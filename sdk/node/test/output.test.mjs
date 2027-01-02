import assert from 'node:assert/strict'
import test from 'node:test'

import { Client, RunboxError } from '../dist/index.js'

function jsonFetch(payload, status = 200) {
  return async () => new Response(JSON.stringify(payload), {
    status, headers: { 'Content-Type': 'application/json' },
  })
}

test('exec sends output options and decodes log metadata', async () => {
  const requests = []
  const client = new Client({
    baseUrl: 'http://runbox.test', token: 'k', identity: 'alice',
    fetch: async (url, init) => {
      requests.push({ url: String(url), init })
      return jsonFetch({
        exit_code: 0, stdout: 'preview', files: [], queue_ms: 0,
        log_path: 'work/run.log', output_lines: 7, output_bytes: 4096,
        output_truncated: true, log_truncated: true,
      })()
    },
  })
  const result = await client.exec('true', {
    maxOutputLines: 3, maxOutputTokens: 2048, outputLog: 'work/run.log',
  })
  const request = requests.find((item) => item.url.endsWith('/v1/exec'))
  const body = JSON.parse(String(request.init.body))
  assert.equal(body.max_output_lines, 3)
  assert.equal(body.max_output_tokens, 2048)
  assert.equal(body.output_log, 'work/run.log')
  assert.equal(result.log_path, 'work/run.log')
  assert.equal(result.output_lines, 7)
  assert.equal(result.output_bytes, 4096)
  assert.equal(result.output_truncated, true)
  assert.equal(result.log_truncated, true)
})

test('exec errors carry output log metadata', async () => {
  const client = new Client({
    baseUrl: 'http://runbox.test', token: 'k', identity: 'alice',
    fetch: jsonFetch({
      code: 'timeout', message: 'timed out', log_path: 'work/timeout.log',
      output_lines: 3, output_bytes: 24, output_truncated: true, log_truncated: false,
    }, 409),
  })
  await assert.rejects(client.exec('true'), (error) => {
    assert.ok(error instanceof RunboxError)
    assert.equal(error.status, 409)
    assert.equal(error.logPath, 'work/timeout.log')
    assert.equal(error.outputLines, 3)
    assert.equal(error.outputBytes, 24)
    assert.equal(error.outputTruncated, true)
    assert.equal(error.logTruncated, false)
    return true
  })
})

test('late failure envelopes carry output log metadata', async () => {
  const client = new Client({
    baseUrl: 'http://runbox.test', token: 'k', identity: 'alice',
    fetch: jsonFetch({
      error: {
        code: 'timeout', message: 'timed out', log_path: 'work/late.log',
        output_lines: 5, output_bytes: 40, output_truncated: true,
      },
      status: 409,
    }),
  })
  await assert.rejects(client.exec('true'), (error) => {
    assert.ok(error instanceof RunboxError)
    assert.equal(error.status, 409)
    assert.equal(error.logPath, 'work/late.log')
    assert.equal(error.outputLines, 5)
    assert.equal(error.outputBytes, 40)
    assert.equal(error.outputTruncated, true)
    return true
  })
})

test('session and job requests send output options', async () => {
  const bodies = []
  const client = new Client({
    baseUrl: 'http://runbox.test', token: 'k', identity: 'alice',
    fetch: async (url, init) => {
      bodies.push({ url: String(url), body: init.body ? JSON.parse(String(init.body)) : undefined })
      return jsonFetch({})()
    },
  })
  await client.execSession('0'.repeat(32), 'pass', {
    maxOutputLines: 2, maxOutputTokens: 100, outputLog: 'work/session.log',
  })
  await client.startJob('true', {
    maxOutputLines: 4, maxOutputTokens: 200, outputLog: 'work/job.log',
  })
  const session = bodies.find((item) => item.url.endsWith('/exec'))
  const job = bodies.find((item) => item.url.endsWith('/v1/jobs'))
  assert.equal(session.body.max_output_lines, 2)
  assert.equal(session.body.output_log, 'work/session.log')
  assert.equal(job.body.max_output_lines, 4)
  assert.equal(job.body.output_log, 'work/job.log')
})

test('execStream sends output options', async () => {
  let body
  const client = new Client({
    baseUrl: 'http://runbox.test', token: 'k', identity: 'alice',
    fetch: async (_url, init) => {
      body = JSON.parse(String(init.body))
      return new Response('{"type":"exit","result":{"exit_code":0}}\n', {
        status: 200, headers: { 'Content-Type': 'application/x-ndjson' },
      })
    },
  })
  const events = []
  for await (const event of client.execStream('true', {
    maxOutputLines: 5, maxOutputTokens: 300, outputLog: 'work/stream.log',
  })) events.push(event.type)
  assert.equal(body.max_output_lines, 5)
  assert.equal(body.max_output_tokens, 300)
  assert.equal(body.output_log, 'work/stream.log')
  assert.deepEqual(events, ['exit'])
})

test('text pages send both budgets and preserve the byte cursor', async () => {
  const urls = []
  const client = new Client({
    baseUrl: 'http://runbox.test', token: 'k', identity: 'alice',
    fetch: async url => { urls.push(new URL(url)); return jsonFetch({ content: 'hello', next_byte: 5 })() },
  })
  const page = await client.readText('main.py', { max_lines: 3, max_tokens: 1 })
  const query = urls.at(-1).searchParams
  assert.equal(query.get('max_lines'), '3')
  assert.equal(query.get('max_tokens'), '1')
  assert.equal(query.has('max_bytes'), false)
  assert.equal(page.next_byte, 5)
})
