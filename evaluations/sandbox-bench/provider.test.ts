import { expect, test } from 'bun:test'
import { relative, runboxProvider } from './provider.ts'

test('only workspace paths reach the Runbox file API', () => {
  expect(relative('/workspace/目录/input file')).toBe('目录/input file')
  for (const path of ['/etc', '/workspace/../a', '/workspace//x', '/workspace/x\\foo', '/workspace-b/x']) {
    expect(() => relative(path)).toThrow()
  }
})

test('destruction and lookup are limited to this run', async () => {
  const provider = runboxProvider('http://127.0.0.1:1', 'unused', 'observer')
  const info = await provider.create({ labels: { run: 'this' } })
  expect(await provider.list({ run: 'that' })).toEqual([])
  expect(await provider.list({ run: 'this' })).toEqual([info])
  await expect(provider.destroy('unrelated')).rejects.toThrow('Unknown Runbox')
  await expect(provider.create({ labels: {}, size: 'large' })).rejects.toThrow()
})

test('only an observed deletion and a subsequent not_found prove absence', async () => {
  let missing = false
  let denied = false
  let deletes = 0
  const server = Bun.serve({
    hostname: '127.0.0.1', port: 0,
    fetch(req) {
      const url = new URL(req.url)
      if (req.method === 'DELETE' && url.pathname === '/v1/workspace') {
        deletes++
        missing = true
        return Response.json({})
      }
      if (/^\/admin\/v1\/identities\/[a-f0-9]{64}\/files$/.test(url.pathname)) {
        if (denied) return Response.json({ code: 'denied' }, { status: 403 })
        if (missing) return Response.json({ code: 'not_found' }, { status: 404 })
        return Response.json({ entries: [] })
      }
      // No cluster routing in this local fixture.
      return Response.json({ code: 'unsupported' }, { status: 404 })
    },
  })
  try {
    const provider = runboxProvider(server.url.origin, 'runner', 'observer')
    const { id } = await provider.create({ labels: {} })
    await provider.destroy(id)
    expect(deletes).toBe(1)
    expect(await provider.native(id)()).toEqual({ id, state: 'deleted' })
    denied = true
    await expect(provider.native(id)()).rejects.toThrow('could not be verified')
    const other = await provider.create({ labels: {} })
    await expect(provider.destroy(other.id)).rejects.toThrow()
    expect(deletes).toBe(2)
    denied = false
    await expect(provider.native(other.id)()).rejects.toThrow('Unknown workspace')
  } finally {
    server.stop(true)
  }
})
