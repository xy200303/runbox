# Runbox 官网

[runbox.xyun.dev](https://runbox.xyun.dev) 采用 Fumapress 独立版，以 Waku、React、TypeScript 和 Vite 构建静态站点。文档使用 Fumadocs UI 的 Spacious 布局。开发环境与 CI 都建议使用 Node.js 24。

在 `website/` 目录运行以下命令启动开发服务器。

```sh
npm ci
npm run dev
```

## 内容与导航

- [首页](src/pages/index.tsx) 由中英文共用，样式见 [home.css](src/styles/home.css)。[app.css](src/app.css) 包含站点主题、字体和文档排版。版本及公共链接集中在 [site.ts](src/site.ts)。
- 在 [文档目录](src/content/docs/) 维护 Markdown 和 MDX。中文使用默认文件名，英文使用同目录的 `.en.md` 或 `.en.mdx` 文件。例如 `guide/api.md` 和 `guide/api.en.md` 分别对应 `/guide/api` 与 `/en/guide/api`。
- 新增页面时同步修改 [中文导航](src/content/docs/meta.json) 和 [英文导航](src/content/docs/meta.en.json)。侧边栏、语言切换与全文搜索由 [press.config.tsx](press.config.tsx) 配置。按 `Ctrl K` 或 `⌘ K` 搜索当前语言的文档。
- [元数据](src/metadata.ts) 包括分享卡片与 JSON-LD。Fumapress 生成规范网址、语言关联、站点地图、逐页 Markdown 和全文文件。构建时[补充双语索引和报告来源](scripts/prepare-site.mjs)。[search.json](src/pages/_api/search.json.ts) 继续为原有客户端提供页面与章节链接。

[工作原理](src/content/docs/guide/%281-overview%29/architecture.mdx) 用 [Architecture.tsx](src/components/Architecture.tsx) 展示单机、集群和编译过程，用 [CallFlow.tsx](src/components/CallFlow.tsx) 展示集群路由、Admin 和网页直传时序。修改图时同步核对中文、英文、窄屏列表与 Markdown 导出。

## 更新测试报告

首页与报告图表读取 [summary.json](../docs/benchmarks/data/v0.4.0/summary.json)。复测后同步更新双语文字、表格及 [public/reports](public/reports/) 中的 PDF 与源码包。运行 `python -X utf8 ../docs/benchmarks/package_v040.py` 同步已校验的 PDF、插图与源码包。复现步骤见[测试报告说明](../docs/benchmarks/README.md)。

## 构建与预览

```sh
npm run build
npm run preview
```

构建会执行类型检查、静态渲染和[站点检查](scripts/check-site.mjs)，核对公开网址、语言对应关系、搜索索引、Markdown、结构化数据与报告文件。需要部署时，在 GitHub Actions 中手动运行 [Pages 工作流](../.github/workflows/pages.yml)，选择 `main` 分支。工作流只发布 `dist/public/`，部署环境无需 Node.js 服务。静态文件同时保留旧版 `.html` 地址，例如 `/guide/api.html` 和 `/guide/api/` 共用同一个规范网址 `/guide/api`。
