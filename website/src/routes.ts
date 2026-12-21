import { defineRouteMiddleware, type StarlightRouteData } from '@astrojs/starlight/route-data'

// GitHub Pages serves these .html files at the extensionless URLs in the sitemap.
function publicUrl(url: string) {
  return url.replace(/\/index\.html$/, '/').replace(/\.html$/, '')
}

function normalizeSidebar(entries: StarlightRouteData['sidebar']) {
  for (const item of entries) {
    if (item.type === 'group') normalizeSidebar(item.entries)
    else if (item.href.startsWith('/')) item.href = publicUrl(item.href)
  }
}

export const onRequest = defineRouteMiddleware(({ locals }) => {
  const route = locals.starlightRoute
  route.siteTitleHref = publicUrl(route.siteTitleHref)
  if (route.id === '404') {
    // GitHub Pages uses one shared error document for all locales.
    route.head = route.head.filter(({ attrs }) => !attrs?.hreflang && attrs?.rel !== 'canonical')
    return
  }
  normalizeSidebar(route.sidebar)
  for (const link of [route.pagination.prev, route.pagination.next]) {
    if (link?.href.startsWith('/')) link.href = publicUrl(link.href)
  }
  for (const { attrs } of route.head) {
    if (!attrs) continue
    if ((attrs.rel === 'canonical' || attrs.hreflang) && typeof attrs.href === 'string') {
      attrs.href = publicUrl(attrs.href)
    }
    if (attrs.property === 'og:url' && typeof attrs.content === 'string') {
      attrs.content = publicUrl(attrs.content)
    }
    if (attrs.property === 'og:type' && route.entry.data.template === 'splash') {
      attrs.content = 'website'
    }
  }
})
