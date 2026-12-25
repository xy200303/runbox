import { asMarkdown, md } from 'fumapress/markdown'

type Language = 'zh' | 'en'

export function Architecture({ lang }: { lang: Language }) {
  const t = (zh: string, en: string) => lang === 'en' ? en : zh
  const title = t('集群架构与数据流向', 'Cluster architecture and data paths')
  const admin = t('管理员与平台', 'Operator or platform')
  const sdk = t('业务后端与 Agent', 'Application and agent')
  const route = t('首次选路 / 续期', 'Resolve / refresh')
  const control = t('分配节点 · 签发 JWT', 'Placement · issue JWTs')
  const operations = t('配置与审计', 'Settings and audit')
  const direct = t('直连 · HTTP / WS / MCP', 'Direct · HTTP / WS / MCP')
  const stream = t('命令、终端、文件与日志', 'Commands, terminals, files and logs')
  const gateway = t('身份验证与资源限制', 'Identity and resource limits')
  const host = t('本地持久卷', 'Private volume')
  const disk = t('工作目录 · UID 映射', 'Workspaces · UID mapping')
  const db = t('内置 SQLite（单主）或 PG + Redis', 'Built-in SQLite or PG + Redis')
  const heartbeat = t('心跳 / 热迁移', 'Health / migrate')
  const lease = t('租约与策略', 'Lease + policy')
  const paths = [
    [admin, 'Admin API', operations], [sdk, 'Primary / Controller', route],
    [sdk, 'Worker', stream], ['Worker', 'Primary / Controller', heartbeat],
    ['Primary / Controller', 'Worker', lease], ['Primary / Controller', 'SQLite / PG + Redis', db],
    ['Worker', host, disk],
  ]
  const lines = paths.map(([from, to, label]) => from + ' → ' + to + ' · ' + label)
  if (asMarkdown()) return md`**${title}**\n\n- ${lines.join('\n- ')}\n`
  const block = (x: number, y: number, name: string, note: string) =>
    <g transform={`translate(${x},${y})`}>
      <rect width="280" height="76" rx="12" className="rb-box" />
      <text x="140" y="31" className="rb-node">{name}</text>
      <text x="140" y="55">{note}</text>
    </g>
  return <figure className="rb-flow rb-map not-prose my-6 rounded-xl border bg-fd-card">
    <figcaption>{title}</figcaption>
    <svg viewBox="0 0 700 465" aria-hidden="true">
      <defs>
        <marker id="rb-tip" viewBox="0 0 10 10" refX="9" refY="5" markerWidth="6" markerHeight="6" orient="auto-start-reverse">
          <path d="M0 0L10 5L0 10Z" fill="context-stroke" />
        </marker>
      </defs>
      {block(8, 4, admin, 'Admin  /  AdminClient')}
      {block(412, 4, sdk, 'Client  ·  Go / Python / Node.js')}
      <g className="rb-control">
        <path d="M102 80V171" />
        <text x="102" y="120">Admin API</text>
        <text x="102" y="140">:8100</text>
        <path d="M450 80V124H250V171" strokeDasharray="5 4" />
        <text x="350" y="112">{route}</text>
      </g>
      <g className="rb-stream">
        <path d="M574 80V171" />
        <text x="574" y="120">{direct}</text>
        <text x="574" y="140">:8099</text>
      </g>
      <g className="rb-control">
        <rect x="8" y="174" width="280" height="142" rx="14" />
        <text x="148" y="207" className="rb-node">Primary / Controller</text>
        <text x="148" y="237">{control}</text>
        <text x="148" y="261">{operations}</text>
        <text x="148" y="286">{t('节点注册 · 本机可选调度', 'Registration · optional local pool')}</text>
        <path d="M410 224H290" /><text x="350" y="213">{heartbeat}</text>
        <path d="M290 280H410" /><text x="350" y="269">{lease}</text>
        <path d="M148 316V379" /><text x="148" y="352">{t('集群状态', 'Cluster state')}</text>
      </g>
      <g className="rb-stream">
        <rect x="412" y="174" width="280" height="142" rx="14" />
        <text x="552" y="207" className="rb-node">Worker × N (:8099)</text>
        <text x="552" y="237">{gateway}</text>
        <text x="552" y="261">{stream}</text>
        <text x="552" y="286">{t('裸盘文件 + exec.sock 容器池', 'Host disk + exec.sock pool')}</text>
        <path d="M552 316V379" /><text x="552" y="352">{t('每个节点独立读写', 'Local reads and writes')}</text>
      </g>
      {block(8, 382, 'SQLite / PG + Redis', db)}
      {block(412, 382, host, disk)}
    </svg>
    <ol>{paths.map(([from, to, label], i) =>
      <li key={i}><strong>{from} → {to}</strong>{label}</li>)}</ol>
  </figure>
}

export function ExecutionFlow({ lang }: { lang: Language }) {
  const en = lang === 'en'
  const title = en ? 'From a source file to a PDF' : '一份源文件如何变成 PDF'
  const steps = en ? [
    ['Application', 'Verify Alice and select acme / alice'],
    ['Route', 'Standalone uses its own service. A cluster client resolves the assigned Worker.'],
    ['Authorize', 'Check permissions and the resource limits for each request.'],
    ['Upload', 'Write report.tex as the workspace user.'],
    ['Run', 'Run XeLaTeX and check the exit code and build log.'],
    ['Download', 'Read out/report.pdf from the same workspace.'],
  ] : [
    ['业务后端', '验证 Alice 的登录状态，选定 acme / alice。'],
    ['确定节点', '单机直接访问服务。集群由 SDK 找到工作区所属的 Worker。'],
    ['检查权限和资源', '每次请求都检查授权范围和对应的资源限制。'],
    ['上传源文件', '以工作区用户的权限写入 report.tex。'],
    ['执行编译', '运行 XeLaTeX，检查退出码和编译日志。'],
    ['下载结果', '从同一工作区读取 out/report.pdf，返回给用户。'],
  ]
  if (asMarkdown()) return md`**${title}**\n\n${steps.map(([action, detail], i) =>
    (i + 1) + '. ' + action + ' · ' + detail).join('\n')}\n`
  return <figure className="rb-pipeline not-prose my-6">
    <figcaption>{title}</figcaption>
    <ol>{steps.map(([action, detail], i) => <li key={action}>
      <span aria-hidden="true">{i + 1}</span><strong>{action}</strong><div>{detail}</div>
    </li>)}</ol>
  </figure>
}

export function Standalone({ lang }: { lang: Language }) {
  const en = lang === 'en'
  const title = en ? 'Single host: bare-disk file channel and 3-tier container pool' : '单机宿主机：裸盘高速文件通道与三态容器池'
  const ingress = en ? 'Application backend' : '业务后端或浏览器直传'
  const policy = en ? 'Single port :8099 — check permissions, identity and resource limits' : '单端口 :8099 — 检查调用权限、工作区身份和资源预算'
  const workers = en
    ? ['Bare-disk files & Presign (/v1/path, /v1/transfers)', 'exec.sock → runbox-exec (shared / dedicated / ephemeral)']
    : ['裸盘高速文件与预签名直传（不唤醒休眠容器）', 'exec.sock → runbox-exec（shared / dedicated / ephemeral）']
  const volume = en ? 'Host data directory' : '宿主机数据目录'
  const ws = en ? '0700 roots by identity' : '按身份 0700 隔离的工作区'
  const state = en ? 'SQLite database and UID records' : '内置 SQLite 数据库与 UID 映射'
  if (asMarkdown()) return md`**${title}**\n\n${ingress} → Client → runboxd → ${policy} → ${workers.join(' / ')} → ${volume} (workspaces/, state/)`
  return <figure className="rb-local not-prose my-6">
    <figcaption>{title}</figcaption>
    <div>{ingress} · Client</div>
    <span>↓ &nbsp; HTTP · WebSocket · MCP &nbsp; ↑</span>
    <div className="rb-process">
      <strong>runboxd (:8099)</strong>
      <p>{policy}</p>
      <section>{workers.map(role => <div key={role}>{role}</div>)}</section>
    </div>
    <span>↓ &nbsp; Linux UID / GID + UDS exec.sock &nbsp; ↑</span>
    <div>
      <strong>{volume} · /var/lib/runbox</strong>
      <section>
        <div><code>workspaces/</code>{ws}</div>
        <div><code>state/</code>{state}</div>
      </section>
    </div>
  </figure>
}
