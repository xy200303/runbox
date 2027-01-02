import { randomUUID } from 'node:crypto'
import { buffer } from 'node:stream/consumers'
import type { Provider, SandboxInfo } from '@opencoredev/sandbox-sdk/provider'
import { AdminClient, Client, RunboxError, canonicalKey } from '../../sdk/node/dist/index.js'

export function relative(path: string): string {
  if (path === '/workspace') return ''
  const parts = path.split('/')
  if (parts.shift() !== '' || parts.shift() !== 'workspace' ||
      parts.some(s => !s || s === '.' || s === '..' || /[\\\0]/.test(s))) {
    throw new Error('Expected a path under /workspace')
  }
  return parts.join('/')
}

function quote(value: string) {
  return "'" + value.replaceAll("'", "'\\''") + "'"
}

async function unsupported(): Promise<never> {
  throw new Error('Unsupported by the Runbox workspace benchmark profile')
}

// Only a handle created by this run can address or remove a workspace.
// Runbox provisions it lazily, inside the measured first command.
type Observation = { id: string; state: 'running' | 'deleted' }

export function runboxProvider(baseUrl: string, token: string, observerToken: string,
                               group = 'default'): Provider<() => Promise<Observation>> {
  const observer = new AdminClient({ baseUrl, token: observerToken })
  const namespace = 'bench'
  const inspected = new Set<string>()
  const browse = (id: string) => observer.browseWorkspace(
    canonicalKey({ identity: id, group, namespace }), { group, namespace })
  const live = new Map<string, { info: SandboxInfo; client: Client }>()
  function owned(id: string) {
    const entry = live.get(id)
    if (!entry) throw new Error('Unknown Runbox benchmark workspace')
    return entry
  }

  return {
    name: 'runbox',
    keyMode: 'best-effort',
    processMode: 'unsupported',
    inlineActivity: true,
    capabilities: new Set(),
    async create(input) {
      input.signal?.throwIfAborted()
      if (input.size || input.from || input.network || input.key ||
          Object.keys(input.env ?? {}).length || input.secretNames?.length) return unsupported()
      // The upstream runner requests a preview port for all scenarios.
      // This profile never publishes ports or runs the preview scenarios.
      const id = 'bench-' + randomUUID()
      const info: SandboxInfo = {
        id, labels: { ...input.labels }, state: 'running', createdAt: Date.now(),
      }
      const client = new Client({ baseUrl, token, identity: id, group, namespace })
      live.set(id, { info, client })
      return info
    },
    async connect(id) { return owned(id).info },
    async list(labels) {
      return [...live.values()].map(x => x.info).filter(info =>
        Object.entries(labels).every(([k, v]) => info.labels[k] === v))
    },
    find: unsupported,
    async destroy(id) {
      const client = owned(id).client
      // A missing workspace is evidence only if the observer could see it
      // before the deletion. Always attempt cleanup, even if this read fails.
      try {
        await browse(id)
        inspected.add(id)
      } finally {
        await client.deleteWorkspace()
        live.delete(id)
      }
    },
    async exec(id, input) {
      input.signal?.throwIfAborted()
      if (input.stdin !== undefined || input.streaming) return unsupported()
      const cwd = relative(input.cwd)
      const env = Object.entries(input.env).map(([key, value]) => {
        if (!/^[A-Za-z_][A-Za-z0-9_]*$/.test(key) || key.startsWith('RUNBOX_')) {
          throw new Error('Invalid benchmark variable')
        }
        return 'export ' + key + '=' + quote(value)
      })
      const prefix = cwd ? ['cd -- ' + quote(cwd) + ' || exit 1'] : []
      let command = input.command
      if (input.activityPath) {
        // A shared Runbox container has one /tmp for many UIDs. Keep the
        // SDK activity marker in this workspace until the child shell exits.
        const name = input.activityPath.split('/').pop()
        if (!name || !/^[a-f0-9-]{36}$/i.test(name)) throw new Error('Invalid activity marker')
        const marker = '.sandbox-sdk/runs/' + name
        prefix.unshift(
          'umask 077',
          'mkdir -p .sandbox-sdk/runs || exit 1',
          'marker="$PWD/' + marker + '"',
          ': > "$marker" || exit 1',
          "trap 'rm -f -- \"$marker\"' EXIT",
        )
        command = 'sh -c ' + quote(command)
      }
      const result = await owned(id).client.exec([...prefix, ...env, command].join('\n'), {
        timeoutSeconds: Math.max(1, Math.ceil(input.timeoutMs / 1000)), skipOutputs: true,
      })
      input.signal?.throwIfAborted()
      if (result.output_truncated) throw new Error('Runbox truncated command output')
      if (result.stdout) input.onChunk({ stream: 'stdout', text: result.stdout })
      return { exitCode: result.exit_code, timedOut: !!result.timed_out }
    },
    files: {
      writeCreatesParents: true,
      async write(id, path, bytes) {
        await owned(id).client.upload(relative(path), bytes)
      },
      async read(id, path) {
        return buffer(await owned(id).client.openPath(relative(path)))
      },
      stat: unsupported, list: unsupported, remove: unsupported, mkdir: unsupported,
    },
    native(id) {
      return async () => {
        if (!inspected.has(id) && !live.has(id)) throw new Error('Unknown workspace')
        try {
          await browse(id)
          return { id, state: 'running' }
        } catch (error) {
          if (inspected.has(id) && !live.has(id) && error instanceof RunboxError &&
              error.status === 404 && error.code === 'not_found') return { id, state: 'deleted' }
          throw new Error('Workspace existence could not be verified')
        }
      }
    },
    previewUrl: unsupported,
  }
}
