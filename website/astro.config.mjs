import { defineConfig } from 'astro/config'
import starlight from '@astrojs/starlight'

export default defineConfig({
  site: 'https://runbox.xyun.dev',
  trailingSlash: 'never',
  build: { format: 'file' },
  integrations: [
    starlight({
      title: 'Runbox',
      routeMiddleware: './src/routes.ts',
      titleDelimiter: '·',
      favicon: '/assets/logo.svg?v=star',
      locales: {
        root: { label: '简体中文', lang: 'zh-CN' },
        en: { label: 'English', lang: 'en' },
      },
      social: [{ icon: 'github', label: 'GitHub', href: 'https://github.com/xy200303/runbox' }],
      editLink: { baseUrl: 'https://github.com/xy200303/runbox/edit/main/website/' },
      customCss: ['./src/styles/theme.css'],
      components: {
        Head: './src/components/Head.astro',
        SiteTitle: './src/components/Brand.astro',
        Hero: './src/components/Hero.astro',
      },
      sidebar: [
        {
          label: '开始使用', translations: { en: 'Getting started' },
          items: ['guide/quickstart', 'guide/identity', 'guide/deploy'],
        },
        {
          label: '接入与示例', translations: { en: 'Integration' },
          items: ['guide/agent', 'guide/api', 'guide/latex'],
        },
        { label: '评估', translations: { en: 'Evaluation' }, items: ['validation'] },
      ],
    }),
  ],
})
