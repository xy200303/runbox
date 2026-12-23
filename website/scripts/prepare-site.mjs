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
  `Version ${version}. Each identity has a separate Linux UID and workspace. All identities share a kernel. Keep business tokens on a trusted backend. Select a workspace by identity and optional namespace. In cluster mode, SDKs send commands and file streams directly to the assigned Worker.`,
  'Use exec with rg for search. Coordinate concurrent writes in the caller. Use HTTP for streaming file transfers.',
]
const references = [
  '## Sources', '',
  `- [Release ${version}](${repo}/releases/tag/v${version})`,
  `- [Architecture and execution flow](${origin}/en/guide/architecture)`,
  `- [Client and AdminClient](${origin}/en/guide/clients)`,
  `- [Token roles and rotation](${origin}/en/guide/tokens)`,
  `- [Presigned upload and download flow](${origin}/en/guide/transfers)`,
  `- [Cluster and SDK routing](${origin}/en/guide/cluster)`,
  `- [Admin and resource policies](${origin}/en/guide/operations)`,
  `- [HTTP API](${repo}/blob/main/docs/api.md)`,
  `- [Agent API and SDK matrix](${repo}/blob/main/docs/agent-api.md)`,
  `- [Performance and security report, PDF in Chinese](${origin}${report})`,
  `- [LaTeX sources and raw benchmark data](${origin}${sources})`,
  `- [Reproduction steps](${repo}/tree/main/docs/benchmarks)`,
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
    '```sh', 'docker pull xy200303/runbox:v' + version, '```', '',
    ...docs.map(doc => `- [${doc.title}](${origin}${doc.href})`),
    `- [GitHub](${repo})`,
  ])
  index.push('', en ? '## English' : '## 简体中文', '')
  for (const page of [landing, ...docs]) {
    // GitHub Pages used to serve /guide/api.html at both /guide/api and
    // /guide/api.html. Keep bookmarks and incoming links to those files valid.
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
