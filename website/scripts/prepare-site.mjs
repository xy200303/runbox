import { copyFileSync, readFileSync, writeFileSync } from 'node:fs'
import { home } from '../src/home.ts'
import { origin, repo, report, sources, version } from '../src/site.ts'

const output = new URL('../dist/public/', import.meta.url)
const read = name => readFileSync(new URL(name, output), 'utf8')
const write = (name, lines) => writeFileSync(new URL(name, output), lines.join('\n') + '\n')

// Fumapress exports the documentation collection. Include both custom homepages
// and keep the original HTML links available next to the new Markdown links.
const pages = JSON.parse(read('search.json')).filter(page => !page.href.includes('#'))
const overview = [
  '# Runbox', '',
  '> ' + home.en.description, '',
  `Version ${version}. Single port :8099 serves sandbox data APIs (/v1/*, /mcp, presigned transfers) and the /admin/ Admin UI. Workloads isolate across three tiers: Group (physical container pool, image, quotas, and public_only/none/full egress), Namespace (unrestricted multi-tenant logical partition), and Identity (dedicated Linux UID + 0700 workspace). Lock-free rb_<8hex>_<secret> tokens support 4 built-in roles and zero-downtime grace-period rotation, while single-host and multi-host clusters share identical SDK initialization.`,
  'Official SDKs are available for Python (runbox-sdk), Node.js (runbox-sdk), and pure Go (github.com/xy200303/runbox/sdk/go/runbox), alongside HTTP, WebSocket PTY, and Streamable HTTP MCP (/mcp).',
]
const references = [
  '## Sources', '',
  `- [Release ${version}](${repo}/releases/tag/v${version})`,
  `- [Quick start](${origin}/en/guide/quickstart)`,
  `- [Architecture and execution flow](${origin}/en/guide/architecture)`,
  `- [Python, Node.js, and Go SDK matrix](${origin}/en/guide/clients)`,
  `- [Business spaces and token permissions](${origin}/en/guide/tokens)`,
  `- [Sandbox Data API reference](${origin}/en/guide/api)`,
  `- [Management and Admin API reference](${origin}/en/guide/admin-api)`,
  `- [CLI, environment variables, and Prometheus metrics](${origin}/en/guide/cli-config)`,
  `- [Presigned browser upload and download flow](${origin}/en/guide/transfers)`,
  `- [Cluster and live workspace migration](${origin}/en/guide/cluster)`,
  `- [Run Sandbox Bench, Harbor and Inspect AI](${origin}/en/evaluation)`,
  `- [v0.5.0 performance and security report, PDF in Chinese](${origin}${report})`,
  `- [v0.5.0 LaTeX sources and raw benchmark data](${origin}${sources})`,
]

const index = [...overview]
const full = [...overview]
for (const lang of ['zh', 'en']) {
  const en = lang === 'en'
  const href = en ? '/en' : '/'
  const { title, description } = home[lang]
  const file = page => page.href === '/' ? 'index.md' : page.href.slice(1) + '.md'
  const docs = pages.filter(page => page.href.startsWith('/en/') === en)
  const landing = { title, text: description, href }
  write(file(landing), [
    `# Runbox — ${title}`, '', description, '',
    '```sh',
    'curl -fL https://raw.githubusercontent.com/xy200303/runbox/main/deploy/install.sh -o install.sh && sudo sh install.sh',
    '```', '',
    ...docs.map(doc => `- [${doc.title}](${origin}${doc.href})`),
    `- [GitHub](${repo})`,
  ])
  index.push('', en ? '## English' : '## 简体中文', '')
  for (const page of [landing, ...docs]) {
    if (page.href !== '/') {
      const path = page.href.slice(1)
      copyFileSync(new URL(path + '/index.html', output), new URL(path + '.html', output))
    }
    index.push(`- [${page.title}](${origin}${page.href}) ([Markdown](${origin}/${file(page)})) — ${page.text}`)
    full.push('', read(file(page)).trim())
  }
}
write('llms.txt', [...index, '', `- [Full text](${origin}/llms-full.txt)`, '', ...references])
write('llms-full.txt', [...full, '', ...references])
