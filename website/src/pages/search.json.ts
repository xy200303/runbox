import { guides } from '../site'

type Page = {
  frontmatter: { description: string }
  getHeadings(): { depth: number; text: string; slug: string }[]
}

const pages = import.meta.glob<Page>('./**/*.{md,mdx}', { eager: true })
const sources = import.meta.glob<string>('./**/*.{md,mdx}', { query: '?raw', import: 'default', eager: true })

function plainText(markdown: string) {
  return markdown
    .replace(/^```.*$|^\|[\s|:-]+\|$/gm, ' ')
    .replace(/\[([^\]]+)\]\([^)]+\)/g, '$1')
    .replace(/<[^>]+>|[|#*`]/g, ' ')
    .replace(/\s+/g, ' ')
    .trim()
}

export function GET() {
  const index = guides.flatMap(({ href, title }) => {
    const key = Object.keys(pages).find(file => file.replace(/^\.|\.mdx?$/g, '') === href)
    if (!key) throw new Error('Missing guide: ' + href)
    const page = pages[key]
    const sections = sources[key].split(/^#{2,3} .+$/m)
    return [
      { title, href, text: page.frontmatter.description },
      ...page.getHeadings().filter(h => h.depth === 2 || h.depth === 3).map((heading, i) => ({
        title: title + ' / ' + heading.text,
        href: href + '#' + heading.slug,
        text: plainText(sections[i + 1] || ''),
      })),
    ]
  })
  return Response.json(index)
}
