# Runbox 官网

[runbox.xyun.dev](https://runbox.xyun.dev) 使用 Astro 和 Starlight 静态构建，GitHub Pages 自动发布。建议使用 Node.js 24。在 `website/` 目录执行以下命令。

```sh
npm ci
npm run dev
```

## 内容与导航

- [中文首页与指南](src/content/docs/) 对应根路径，[英文文档](src/content/docs/en/) 对应 `/en`。新增页面时同时提供两个语言版本，在 [astro.config.mjs](astro.config.mjs) 注册侧边栏条目。
- [组件](src/components/) 负责首页、品牌、SDK 示例、分享信息和报告图表。主题样式在 [theme.css](src/styles/theme.css)，版本和公共资源路径在 [site.ts](src/site.ts)。
- [路由中间件](src/routes.ts) 保留无扩展名的公开链接。Starlight 生成语言关联、站点地图和 Pagefind 索引，构建预览中可以使用 `Ctrl K` 或 `⌘ K` 搜索。
- [llms.txt](src/pages/llms.txt.ts) 根据文档集合生成双语索引和测试来源。[search.json](src/pages/search.json.ts) 供旧版客户端使用。

## 更新验证报告

首页与验证页的图表读取 [summary.json](../docs/benchmarks/data/summary.json)。复测后同步更新两页的文字和表格，并将审核过的 PDF 与源码包放入 [public/reports](public/reports/)。构建时 Astro 会原样发布这两个文件。复现步骤见[测试报告说明](../docs/benchmarks/README.md)。

## 构建与预览

```sh
npm run build
npm run preview
```

静态文件输出到 `dist/`。构建结束后，[站点检查](scripts/check-site.mjs) 会核对公开路径、语言对应关系、Pagefind 收录数、规范网址、结构化数据和 `llms.txt`。CI 和 [Pages 工作流](../.github/workflows/pages.yml) 都使用该目录。已有文章继续输出为 `.html` 文件，保留旧版链接。工程文档见[仓库文档索引](../docs/README.md)。
