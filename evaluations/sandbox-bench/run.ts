import { main } from './.upstream/bench/src/cli.ts'
import { bindRunbox } from './.upstream/bench/src/connections.ts'
import { runboxProvider } from './provider.ts'

const token = process.env.RUNBOX_TOKEN
if (!token) throw new Error('Set RUNBOX_TOKEN to a runner token for an isolated test group')
const observer = process.env.RUNBOX_OBSERVER_TOKEN
if (!observer) throw new Error('Set RUNBOX_OBSERVER_TOKEN to a read-only observer for namespace bench')
const group = process.env.RUNBOX_GROUP || 'default'
const url = new URL(process.env.RUNBOX_URL || 'http://127.0.0.1:8099')
if (url.username || url.password || url.pathname !== '/' || url.search || url.hash ||
    (url.protocol !== 'https:' && !(url.protocol === 'http:' &&
      ['localhost', '127.0.0.1', '[::1]'].includes(url.hostname)))) {
  throw new Error('Use an HTTPS Runbox origin or loopback HTTP')
}

const runs = process.argv[2] ?? '2'
if (!/^[1-9]\d*$/.test(runs) || process.argv.length > 3) throw new Error('Usage: bun run bench [runs]')
const id = 'runbox-' + crypto.randomUUID()
const provider = runboxProvider(url.origin, token, observer, group)
process.argv = [...process.argv.slice(0, 2), '--providers', 'runbox',
  '--scenarios', 'command,files-1kb,files-10mb', '--runs', runs, '--bursts', '',
  '--run', id, '--out', 'results/' + id]
await main(async name => {
  if (name !== 'runbox') throw new Error('Unexpected provider')
  return { kind: 'ready', name, region: null, cloud: false,
    provider: bindRunbox(provider, url.origin, group, token, observer) }
})
