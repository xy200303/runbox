import type { WakuRouteProps } from 'fumapress'
import { ArrowRight, ArrowUpRight, Files, SquareTerminal, FileDown } from 'lucide-react'
import type { app } from '../../press.config'
import summary from '../../../docs/benchmarks/data/v0.5.0/summary.json'
import { Examples } from '../components/Examples'
import { PullCommand } from '../components/PullCommand'
import { repo, report, version } from '../site'
import '../styles/home.css'

export default function Page({ lang }: WakuRouteProps<typeof app>) {
  const en = lang === 'en'
  const root = en ? '/en' : ''
  const guide = root + '/guide'
  const workflows = [
    {
      icon: Files, href: guide + '/identity',
      title: en ? 'Pick up where you left off' : '保留工作现场',
      body: en ? 'Reuse the same identity to keep files, dependencies and caches across requests.'
        : '每个身份独享文件和依赖目录。下次用同一身份连接，就能从上次的进度继续。',
    },
    {
      icon: SquareTerminal, href: guide + '/agent',
      title: en ? 'Run and debug code' : '执行与调试',
      body: en ? 'Stream a test run, reconnect to a background job or open a WebSocket terminal.'
        : '实时查看测试输出，断线后继续跟踪后台任务，或打开 WebSocket 终端交互调试。',
    },
    {
      icon: FileDown, href: guide + '/latex',
      title: en ? 'Retrieve your results' : '取回运行产物',
      body: en ? 'Build PDFs with XeLaTeX, stream a single file over HTTP or download a directory as tar.'
        : '用 XeLaTeX 编译中文 PDF，通过 HTTP 流式下载文件，或将整个目录打包取回。',
    },
  ]
  return (
    <main className="rb-home">
      <section className="rb-lead">
        <div className="rb-pitch">
          <a className="rb-release" href={repo + '/releases/tag/v' + version}>
            <span>v{version}</span>{en ? 'Release notes' : '查看更新'}<ArrowUpRight size={14} />
          </a>
          <h1>{en ? <>A code sandbox<br />for <em>AI agents</em></> :
            <>AI Agent 的<br /><em>持久化</em>代码沙箱</>}</h1>
          <p>{en ? 'Give every agent a persistent Linux workspace backed by bare-disk fast file channels and a 3-tier container pool. Start on one host and promote in-place to a zero-dependency SQLite cluster.' :
            '通过宿主机裸盘高速文件通道与三态容器池，为每个身份提供独立的 Linux 工作区。单机开箱即用，随时一条命令无损升级为内置 SQLite 多机集群。'}</p>
          <div className="rb-actions">
            <a className="rb-primary" href={guide + '/quickstart'}>
              {en ? 'Get started' : '快速开始'}<ArrowRight size={17} />
            </a>
            <a href={guide + '/architecture'}>{en ? 'How it works' : '工作原理'}</a>
          </div>
          <PullCommand tag={'v' + version} en={en} />
        </div>
        <img className="rb-art" src="/assets/workspace.svg" alt="" width="620" height="506" fetchPriority="high" />
      </section>

      <section className="rb-workflows" aria-label={en ? 'Workflows' : '工作场景'}>
        {workflows.map(({ icon: Icon, title, body, href }) => (
          <a href={href} key={href}>
            <Icon size={23} strokeWidth={1.7} />
            <h2>{title}<ArrowUpRight size={16} /></h2>
            <p>{body}</p>
          </a>
        ))}
      </section>

      <section className="rb-sample">
        <div>
          <span className="rb-kicker">SDK</span>
          <h2>{en ? 'Two requests. One workspace.' : '两次调用，同一个工作区'}</h2>
          <p>{en ? 'Install the host service or start a container, then install an SDK in your project. Write a Python script with one request and run it with the next. You should see 42.' :
            '装好宿主机服务或容器后，在项目里安装 SDK。第一次请求写入 Python 脚本，第二次请求直接运行它，得到 42。'}</p>
          <p>{en ? 'Use HTTP for file transfers, WebSocket for terminals and MCP for agent tools.' :
            '文件传输用 HTTP，交互终端用 WebSocket，也可以通过 MCP 接入智能体。'}</p>
          <a className="rb-link" href={guide + '/quickstart'}>{en ? 'Follow the quick start' : '查看完整接入步骤'}<ArrowRight size={16} /></a>
        </div>
        <Examples />
      </section>

      <section className="rb-measure">
        <div>
          <span className="rb-kicker">{en ? 'Benchmarks' : '性能实测'}</span>
          <h2>{en ? 'How fast is a request?' : '一次请求需要多久？'}</h2>
          <p>{en ? 'Median of 60 warm samples on Linux with 2 CPUs, 2 GiB RAM, tmpfs and loopback. Splitting execution across host exec.sock adds 0.88 ms; a 300,000-file workspace measured 3.44 ms per short command at the median.' :
            '在 2 CPU、2 GiB 内存的 Linux 环境中预热后各测 60 次取中位数。宿主机经 exec.sock 转发至容器池仅增加 0.88 ms；30 万源文件工作区 100 次短命令中位耗时为 3.44 ms。'}</p>
          <a className="rb-link" href={root + '/validation'}>{en ? 'Explore test results' : '查看测试条件和完整结果'}<ArrowRight size={16} /></a>
        </div>
        <dl>
          {[
            { label: en ? 'Short shell command' : '执行 Shell 短命令', value: summary.latency_ms.shell.p50 },
            { label: en ? 'Read 4 KiB of text' : '读取 4 KiB 文本', value: summary.latency_ms.read.p50 },
          ].map(({ label, value }) => (
            <div key={label}><dt>{label}</dt><dd>{value.toFixed(2)} <small>ms</small></dd></div>
          ))}
        </dl>
      </section>

      <aside className="rb-boundary">
        <strong>{en ? 'Three isolation tiers' : '三级隔离边界'}</strong>
        <p>{en ? 'Default shared containers isolate identities via Linux UIDs and 0700 roots. Switch per policy or request to dedicated containers (idle reaping + Wake-on-Traffic) or one-shot ephemeral containers (--network=none and optional gVisor runsc) for untrusted code.' :
          '默认 shared 容器通过独立 Linux UID 与 0700 目录隔离半可信任务；可按策略或单次请求切为 dedicated 独占容器（空闲回收、流量唤醒），或对不可信代码启用 ephemeral 一次性断网容器（支持 gVisor runsc）。'}</p>
        <a className="rb-link" href={guide + '/deploy'}>{en ? 'Deployment guide' : '部署与加固'}<ArrowRight size={16} /></a>
      </aside>

      <footer className="rb-foot">
        <a className="rb-brand" href={root || '/'}><img alt="" width="32" height="32" src="/assets/logo.svg?v=star" />Runbox</a>
        <a href={guide + '/clients'}>SDK</a>
        <a href={guide + '/transfers'}>{en ? 'Browser uploads' : '网页直传'}</a>
        <a href={guide + '/operations'}>Admin</a>
        <a href={guide + '/cluster'}>{en ? 'Cluster' : '集群部署'}</a>
        <a href={repo}>GitHub</a>
        <a href="https://hub.docker.com/r/xy200303/runbox">Docker Hub</a>
        <a href={report}>{en ? 'Benchmark PDF' : 'PDF 报告'}</a>
        <a href="/llms.txt">llms.txt</a>
        <a href={en ? '/' : '/en'} hrefLang={en ? 'zh-CN' : 'en'}>{en ? '简体中文' : 'English'}</a>
      </footer>
    </main>
  )
}
