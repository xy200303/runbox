import { getPressContext } from 'fumapress'

export const getConfig = () => ({ render: 'static' as const })

// Keep the JSON feed for integrations that predate Fumapress's search dialog.
export async function GET() {
  const site = getPressContext()
  const pages = (await site.getLoader()).getPages()
  const index = await Promise.all(pages.map(async (page) => {
    const { title, description } = await site.getPageData(page)
    const body = (await site.getPageText(page)) ?? ''
    // Fumapress includes the rendered heading IDs in the Markdown it exports.
    const headings = [...body.matchAll(/^#{2,3} (.+) \[#([^\]]+)\]$/gm)]
    return [
      { title, href: page.url, text: description },
      ...headings.map((heading, i) => ({
        title: title + ' / ' + heading[1],
        href: page.url + '#' + heading[2],
        text: body.slice(heading.index + heading[0].length, headings[i + 1]?.index)
          .replace(/^```.*$|^\|[\s|:-]+\|$/gm, ' ')
          .replace(/\[([^\]]+)\]\([^)]+\)/g, '$1')
          .replace(/[|#*`]/g, ' ').replace(/\s+/g, ' ').trim(),
      })),
    ]
  }))
  return Response.json(index.flat())
}
