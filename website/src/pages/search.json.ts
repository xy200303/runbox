import { getCollection, render } from 'astro:content'

function plainText(markdown: string) {
  return markdown
    .replace(/^```.*$|^\|[\s|:-]+\|$/gm, ' ')
    .replace(/\[([^\]]+)\]\([^)]+\)/g, '$1')
    .replace(/<[^>]+>|[|#*`]/g, ' ')
    .replace(/\s+/g, ' ')
    .trim()
}

// Retain the original JSON endpoint for existing clients. The UI uses Pagefind.
export async function GET() {
  const docs = await getCollection('docs', ({ data }) => !data.draft && data.template !== 'splash')
  const pages = await Promise.all(docs.map(async (entry) => {
    const { headings } = await render(entry)
    const { title, description } = entry.data
    const href = '/' + entry.id
    const sections = (entry.body ?? '').split(/^#{2,3} .+$/m)
    return [
      { title, href, text: description },
      ...headings.filter(h => h.depth === 2 || h.depth === 3).map((h, i) => ({
        title: title + ' / ' + h.text,
        href: href + '#' + h.slug,
        text: plainText(sections[i + 1] || ''),
      })),
    ]
  }))
  return Response.json(pages.flat())
}
