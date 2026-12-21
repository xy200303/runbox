export const repo = 'https://github.com/xy200303/runbox'
export const description = 'Runbox 是为 AI Agent 打造的轻量 Linux 执行沙箱。一个容器为多个身份提供独立工作区，支持代码执行、文件编辑、交互式终端和后台任务。'

export const guides = [
  { title: '快速开始', href: '/guide/quickstart', icon: 'start', nav: '文档' },
  { title: '身份模型', href: '/guide/identity', icon: 'users' },
  { title: 'HTTP 接口', href: '/guide/api', icon: 'code', nav: 'API 参考' },
  { title: 'Agent 接入', href: '/guide/agent', icon: 'terminal' },
  { title: '部署与加固', href: '/guide/deploy', icon: 'box', nav: '部署指南' },
  { title: '验证报告', href: '/validation', icon: 'chart', nav: '验证报告' },
]

export const nav = guides.filter(guide => guide.nav)
