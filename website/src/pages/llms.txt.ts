import { getCollection } from 'astro:content'
import { origin, repo, version, report, sources } from '../site'

export async function GET() {
  const entries = (await getCollection('docs', ({ data }) => !data.draft))
    .map(({ id, data }) => ({ path: id === 'index' ? '' : id, data }))
    .sort((a, b) => a.path.localeCompare(b.path))

  const lines = [
    '# Runbox',
    '',
    '> Self-hosted Linux workspaces for AI agents. Run commands, edit files and build PDFs using HTTP, WebSocket or MCP.',
    '',
    'Version ' + version + '. One UID and workspace per identity. All identities share a kernel. Keep the runner key on a trusted backend.',
    'Use exec with rg for search. Coordinate writes in the caller. Use HTTP for streaming file transfers.',
  ]
  for (const en of [false, true]) {
    lines.push('', en ? '## English' : '## 简体中文', '')
    for (const { path, data } of entries) {
      if ((path === 'en' || path.startsWith('en/')) !== en) continue
      lines.push(`- [${data.title}](${origin}/${path}): ${data.description}`)
    }
  }
  lines.push('', '## Sources', '',
    `- [Release ${version}](${repo}/releases/tag/v${version})`,
    `- [HTTP API](${repo}/blob/main/docs/api.md)`,
    `- [Agent API and SDK matrix](${repo}/blob/main/docs/agent-api.md)`,
    `- [Performance and security report, PDF in Chinese](${origin}${report})`,
    `- [LaTeX sources and raw benchmark data](${origin}${sources})`,
    `- [Reproduction steps](${repo}/tree/main/docs/benchmarks)`, '')
  return new Response(lines.join('\n'), { headers: { 'Content-Type': 'text/plain; charset=utf-8' } })
}
