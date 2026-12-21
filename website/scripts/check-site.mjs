import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'

const read = path => readFileSync(new URL('../dist/' + path, import.meta.url), 'utf8')
const sitemap = read('sitemap-0.xml')
const urls = new Set(Array.from(sitemap.matchAll(/<loc>([^<]+)<\/loc>/g), m => m[1]))
const origin = 'https://' + read('CNAME').trim()
const index = read('llms.txt')
const { languages } = JSON.parse(read('pagefind/pagefind-entry.json'))

for (const slug of ['', '/guide/quickstart', '/guide/agent', '/guide/api', '/guide/identity',
  '/guide/deploy', '/guide/latex', '/validation']) {
  assert(urls.has(origin + (slug || '/')), 'Missing public page: ' + slug)
}

for (const url of urls) {
  const { pathname } = new URL(url)
  const html = read((pathname.slice(1) || 'index') + '.html')
  const slug = pathname.replace(/^\/en(?=\/|$)/, '').replace(/\/$/, '')
  const zh = origin + (slug || '/')
  const en = origin + '/en' + slug
  assert(urls.has(zh) && urls.has(en), 'Missing translation for ' + url)
  assert(html.includes(`rel="canonical" href="${url}"`), 'Incorrect canonical URL: ' + url)
  assert(html.includes(`hreflang="zh-CN" href="${zh}"`), 'Missing Chinese alternate: ' + url)
  assert(html.includes(`hreflang="en" href="${en}"`), 'Missing English alternate: ' + url)
  assert(index.includes(`](${url})`), 'Missing from llms.txt: ' + url)
  const json = html.match(/<script type="application\/ld\+json">([^<]+)<\/script>/)?.[1]
  assert(json && JSON.parse(json)['@graph'].some(item => item.url === url), 'Invalid JSON-LD: ' + url)
}

assert.equal(languages.en.page_count + languages['zh-cn'].page_count, urls.size)
assert(read('404.html').includes('name="robots" content="noindex"'))
assert(!read('404.html').includes('hreflang="x-default"'))
console.log(`Verified ${urls.size} public pages, language pairs, search and metadata.`)
