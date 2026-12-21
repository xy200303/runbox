# Runbox 官网

使用 Astro 静态构建，GitHub Pages 发布到 [runbox.xyun.dev](https://runbox.xyun.dev)。下面的命令在 `website/` 目录中执行，建议使用 Node.js 24。

```sh
npm ci
npm run dev
```

## 修改内容

- 首页在 [src/pages/index.astro](src/pages/index.astro)，指南在 [src/pages/guide/](src/pages/guide/)，验证报告在 [src/pages/validation.mdx](src/pages/validation.mdx)。
- [src/site.ts](src/site.ts) 管理站点信息、导航与指南顺序。新增指南时，使用 `Guide.astro` 布局并登记路径。
- [src/pages/search.json.ts](src/pages/search.json.ts) 在构建时根据标题和正文生成站内搜索索引。按 `Ctrl K` 或 `⌘ K` 打开搜索。
- `src/components/` 存放复用组件，`src/layouts/` 管理页面结构，`src/styles/` 存放样式，`public/` 保存静态资源和自定义域名。

## 更新验证报告

首页与验证页的图表读取 [summary.json](../docs/benchmarks/data/summary.json)。复测后同步更新两页的文字和表格，并将审核过的 PDF 与源码包放入 [public/reports](public/reports/)。构建时 Astro 会原样发布这两个文件。复现步骤见[测试报告说明](../docs/benchmarks/README.md)。

## 构建与预览

```sh
npm run build
npm run preview
```

静态文件输出到 `dist/`。CI 和 [Pages 工作流](../.github/workflows/pages.yml) 都使用该目录。已有文章继续输出为 `.html` 文件，保留旧版链接。工程文档见[仓库文档索引](../docs/README.md)。
