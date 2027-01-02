// Run the SDK built from this checkout. In your app, import from 'runbox-sdk'.
import { Client } from '../../sdk/node/dist/index.js'

const { RUNBOX_URL, RUNBOX_TOKEN, RUNBOX_IDENTITY, RUNBOX_NAMESPACE } = process.env
if (!RUNBOX_TOKEN) throw new Error('Set RUNBOX_TOKEN')

const client = new Client({
  baseUrl: RUNBOX_URL || 'http://127.0.0.1:8099',
  token: RUNBOX_TOKEN,
  identity: RUNBOX_IDENTITY || 'runbox-demo',
  namespace: RUNBOX_NAMESPACE || undefined,
})

await client.writeText('answer.py', 'print(6 * 7)\n')
const result = await client.exec('python3 answer.py > answer.txt', { timeoutSeconds: 30 })
if (result.exit_code !== 0) throw new Error(result.stdout || 'answer.py failed')
console.log((await client.readText('answer.txt')).content.trim())
