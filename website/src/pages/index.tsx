import type { WakuRouteProps } from 'fumapress'
import { ArrowRight, ArrowUpRight, KeyRound, SquareTerminal, FileDown } from 'lucide-react'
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
      icon: KeyRound, href: guide + '/tokens',
      title: en ? 'Isolate apps & users' : '业务空间与用户持久目录',
      body: en ? 'Issue distinct RUNBOX_TOKEN keys per backend app with isolated directories and containers, while keeping persistent 0700 folders per user.'
        : '用不同 RUNBOX_TOKEN 隔离各后端业务目录与容器配额，每个用户身份独享持久化工作区，下次连接继续上次进度。',
    },
    {
      icon: SquareTerminal, href: guide + '/agent',
      title: en ? 'Commands, sessions, PTY & MCP' : '五种执行方式与 MCP',
      body: en ? 'Run one-off commands, stream NDJSON output, poll detached jobs, keep Python/Node interpreter state, open WebSocket PTYs, or connect via /mcp.'
        : '支持同步执行、实时流式日志、断线续跑后台任务、跨轮次保留变量的解释器会话、WebSocket 终端以及原生 /mcp 工具接入。',
    },
    {
      icon: FileDown, href: guide + '/files',
      title: en ? 'Bare-disk fast file channel' : '宿主机裸盘高速文件通道',
      body: en ? 'Edit UTF-8 code by line or patch, stream multi-gigabyte uploads, download tar archives, or issue single-use presigned URLs directly to browsers.'
        : '按行读写代码或打 Git 补丁，大文件与压缩包直接流式读写宿主机磁盘（无需唤醒休眠容器），还支持浏览器预签名直传。',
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
          <p>{en ? 'Install on Linux, macOS, or Windows in one command. Give every user a persistent Linux workspace backed by bare-disk fast file channels and a zero-port 3-tier container pool, and scale out to a multi-host SQLite cluster.' :
            '支持 Linux、macOS 与 Windows 一键部署。单端口 :8099 同时提供宿主机裸盘高速文件通道、零端口三态沙箱容器池与网页管理台，单机随时一条命令平滑扩展为多机集群。'}</p>
          <div className="rb-actions">
            <a className="rb-primary" href={guide + '/quickstart'}>
              {en ? 'Get started' : '5 分钟快速上手'}<ArrowRight size={17} />
            </a>
            <a href={guide + '/api'}>{en ? 'API Reference' : '完整 API 参考'}</a>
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
          <span className="rb-kicker">Python · Node.js · Go · HTTP</span>
          <h2>{en ? 'Two requests. One persistent workspace.' : '两次调用，同一个持久工作区'}</h2>
          <p>{en ? 'Pass BaseURL, RUNBOX_TOKEN, and user Identity. Write main.py in the first request and run it in the second—files, installed packages, and outputs stay ready for the next turn.' :
            '业务端只需传入服务地址、RUNBOX_TOKEN 与用户身份三个参数。第一次调用写入 main.py，第二次调用直接运行它拿到结果 42，生成的文件会一直保留在该用户目录中。'}</p>
          <p>{en ? 'Every endpoint includes ready-to-copy Python, Node.js, Go, and cURL examples across data and management APIs.' :
            '官网所有功能指南与 API 参考均提供 Python、Node.js、Go 与 cURL 四种语言的完整调用示例。'}</p>
          <a className="rb-link" href={guide + '/clients'}>{en ? 'Browse the full SDK method matrix' : '查看三语言 SDK 方法完整对照表'}<ArrowRight size={16} /></a>
        </div>
        <Examples />
      </section>

      <section className="rb-measure">
        <div>
          <span className="rb-kicker">{en ? 'Benchmarks' : '性能实测'}</span>
          <h2>{en ? 'How fast is a request?' : '一次请求需要多久？'}</h2>
          <p>{en ? 'Median of 60 warm samples on Linux (2 CPUs, 2 GiB RAM). Forwarding execution over host exec.sock adds 0.88 ms; bare-disk 16 MiB presigned uploads reach 227.75 MiB/s without waking sleeping containers; pre-warmed ephemeral containers start in 34.38 ms.' :
            '在 2 CPU、2 GiB 内存的 Linux 环境中预热后实测 60 次取中位数：宿主机经 exec.sock 转发至容器池仅增加 0.88 ms；裸盘 16 MiB 预签名直传吞吐达 227.75 MiB/s 且不唤醒休眠容器；预热待命池使一次性断网容器耗时降至 34.38 ms。'}</p>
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
        <strong>{en ? 'Three isolation tiers' : '三级容器隔离'}</strong>
        <p>{en ? 'Default shared containers isolate users via Linux UIDs and 0700 directories. Switch per space or per call to dedicated containers (idle sleep + Wake-on-Traffic) or one-shot ephemeral containers (--network=none and optional gVisor runsc) for untrusted code.' :
          '默认 shared 容器通过独立 Linux UID 与 0700 目录隔离常规任务；可按业务空间或单次调用切为 dedicated 独占容器（空闲休眠、来请求自动唤醒），或对不可信代码启用 ephemeral 一次性断网容器（支持 gVisor runsc）。'}</p>
        <a className="rb-link" href={guide + '/deploy'}>{en ? 'Deployment guide' : '部署与安全加固'}<ArrowRight size={16} /></a>
      </aside>

      <footer className="rb-foot">
        <a className="rb-brand" href={root || '/'}><img alt="" width="32" height="32" src="/assets/logo.svg?v=star" />Runbox</a>
        <a href={guide + '/clients'}>SDK</a>
        <a href={guide + '/api'}>API</a>
        <a href={guide + '/admin-api'}>Admin API</a>
        <a href={guide + '/cli-config'}>CLI</a>
        <a href={guide + '/transfers'}>{en ? 'Browser uploads' : '网页直传'}</a>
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
