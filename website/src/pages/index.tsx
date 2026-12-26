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
      title: en ? 'Groups, tenants & lock-free tokens' : '业务分组、多租户与无锁令牌',
      body: en ? 'Isolate distinct apps physically by Group while passing any SaaS tenant Namespace freely. Mint rb_<8hex> tokens online and rotate with zero-downtime grace windows.'
        : '按 Group 物理隔离不同业务系统的容器池与目录，组内自由传入任意多租户 Namespace；支持在线签发 rb_ 子令牌与宽限期零停机轮换。',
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

  const painpoints = en
    ? [
        {
          pain: 'Static keys & restart-to-revoke',
          title: '1 Master Key + online rb_<8hex> sub-tokens',
          body: 'Skip multi-env password sprawl and heavy RBAC interpreters. Bitmask + precompiled glob checks run lock-free in < 15 ns, with grace-period rotation and instant revocation.',
        },
        {
          pain: 'Multi-app & SaaS tenants tangled together',
          title: 'Group -> Namespace -> Identity separation',
          body: 'Separate backend apps get isolated container pools and quotas via Group, while SaaS tenants pass any Namespace without minting hundreds of tokens. Single-host and cluster share identical SDK params.',
        },
        {
          pain: 'API keys leaked via env or print(os.environ)',
          title: 'Per-exec ephemeral secrets & output scrubbing',
          body: 'Inject LLM or third-party credentials into child process memory for a single execution only. Matching secret strings in stdout, streams, or job logs are scrubbed to *** automatically.',
        },
        {
          pain: 'Either offline or wide-open to SSRF & metadata',
          title: 'public_only safe egress by default',
          body: 'Kernel unreachable routes block RFC1918 private networks and 169.254.0.0/16 cloud IAM metadata inside the container netns, then drop CAP_NET_ADMIN before exec.sock opens.',
        },
        {
          pain: 'PyTorch / browser crashes & vague exit 137',
          title: 'AI-tuned defaults & exact termination_reason',
          body: 'Auto-sizes /dev/shm from container RAM, clamps OpenBLAS/OMP thread pools to stop CPU thrashing, hides cross-UID /proc entries, and reports oom_killed, timeout, or pids_limit explicitly.',
        },
        {
          pain: 'Per-second cloud billing vs. K8s ops burden',
          title: 'Single-binary self-hosting on 3 OSes',
          body: 'Deploy on Linux, macOS, or Windows in one command with built-in SQLite and the /admin/ Web Console. Keep data on your own disks with 3.09 ms warm starts.',
        },
      ]
    : [
        {
          pain: '痛点：多密钥混乱、换密码必须重启',
          title: '1 把主密钥 + 在线签发 rb_ 子令牌',
          body: '告别环境变量塞满明文密码与重型权限解释器。内存无锁位掩码 + 预编译通配符校验耗时低于 15 ns，支持宽限期零停机轮换、秒级吊销与可选 RUNBOX_READONLY_TOKEN。',
        },
        {
          pain: '痛点：多业务与 SaaS 多租户绑死在一锅',
          title: 'Group -> Namespace -> Identity 三层解耦',
          body: '不同业务系统按 Group 独享容器池、镜像与配额（同 Group 即共享容器）；组内 SaaS 业务自由传入任意租户 Namespace，无需为上百个客户开上百把密钥；单机升集群 SDK 零改参。',
        },
        {
          pain: '痛点：API Key 留存环境或被日志打印泄露',
          title: '单次执行临时内存密钥 + 输出自动脱敏',
          body: '通过 secrets 注入的第三方密钥仅存在于当次子进程内存，不落盘、不驻留会话；一旦出现在 stdout、流式事件或后台任务输出中，网关自动将其抹除为 ***。',
        },
        {
          pain: '痛点：断网调不了模型，开网又打穿内网',
          title: '默认 public_only 安全出网',
          body: '容器启动时通过内核路由封锁 RFC1918 内网网段与 169.254.0.0/16 云主机元数据，并在监听 exec.sock 前永久自毁 CAP_NET_ADMIN 权限，按分组可切 public_only / none / full。',
        },
        {
          pain: '痛点：跑 AI 库莫名崩溃，被杀只给 exit 137',
          title: 'AI 负载开箱调优 + 结构化死因诊断',
          body: '按内存自动扩容 /dev/shm 防止 PyTorch / 浏览器爆共享内存，默认收敛 OpenBLAS / OMP 线程防多核互卡，开启 /proc hidepid=2，直接返回 oom_killed、timeout 或 pids_limit。',
        },
        {
          pain: '痛点：云沙箱按秒计费贵，自建又要搭 K8s',
          title: '单二进制三端自托管 + 裸盘双通道',
          body: 'Linux、macOS、Windows 一条命令装好即带内置 SQLite 与 /admin/ 控制台；数据不出自有服务器，热容器短命令中位 3.09 ms，大文件直写宿主机裸盘不唤醒休眠容器。',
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
          <p>{en ? 'Install on Linux, macOS, or Windows in one command. Isolate apps and SaaS tenants across Group -> Namespace -> Identity, protect egress with public_only routing and secret scrubbing, and scale out to a multi-host cluster with zero SDK changes.' :
            '支持 Linux、macOS 与 Windows 一键部署。单端口 :8099 提供 Group -> Namespace -> Identity 多租户隔离、默认拦截内网与云元数据的安全容器池、宿主机裸盘高速文件通道与网页管理台，单机平滑扩展为多机集群。'}</p>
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
          <p>{en ? 'Pass BaseURL, RUNBOX_TOKEN, and user Identity (plus optional SaaS Namespace). Write main.py in the first request and run it in the second—files, installed packages, and outputs stay ready for the next turn.' :
            '业务端只需传入服务地址、RUNBOX_TOKEN 与用户身份（多租户 SaaS 可再传 Namespace）。第一次调用写入 main.py，第二次调用直接运行拿到结果 42，生成的文件会一直保留在该用户目录中。'}</p>
          <p>{en ? 'Every endpoint includes ready-to-copy Python, Node.js, Go, and cURL examples across data and management APIs.' :
            '官网所有功能指南与 API 参考均提供 Python、Node.js、Go 与 cURL 四种语言的完整调用示例。'}</p>
          <a className="rb-link" href={guide + '/clients'}>{en ? 'Browse the full SDK method matrix' : '查看三语言 SDK 方法完整对照表'}<ArrowRight size={16} /></a>
        </div>
        <Examples />
      </section>

      <section className="rb-painpoints" aria-label={en ? 'Why Runbox' : '为什么选择 Runbox'}>
        <div className="rb-painpoints-head">
          <span className="rb-kicker">{en ? 'Why Runbox' : '直击痛点'}</span>
          <h2>{en ? 'Built for what breaks in other sandboxes' : '把同类代码沙箱踩过的坑，做成开箱默认项'}</h2>
        </div>
        <div className="rb-painpoints-grid">
          {painpoints.map(({ pain, title, body }) => (
            <article key={title} className="rb-pain-card">
              <span className="rb-pain-tag">{pain}</span>
              <h3>{title}</h3>
              <p>{body}</p>
            </article>
          ))}
        </div>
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
        <p>{en ? 'Default shared containers isolate users via Linux UIDs and 0700 directories. Switch per group or per call to dedicated containers (idle sleep + Wake-on-Traffic) or one-shot ephemeral containers (--network=none and optional gVisor runsc) for untrusted code.' :
          '默认 shared 容器通过独立 Linux UID 与 0700 目录隔离常规任务；可按业务分组或单次调用切为 dedicated 独占容器（空闲休眠、来请求自动唤醒），或对不可信代码启用 ephemeral 一次性断网容器（支持 gVisor runsc）。'}</p>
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
