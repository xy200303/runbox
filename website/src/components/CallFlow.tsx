import { asMarkdown, md } from 'fumapress/markdown'

type Flow = {
  title: string
  actors: string[]
  steps: [from: number, to: number, label: string, stream?: boolean][]
}

function diagrams(en: boolean): Record<'cluster' | 'transfer' | 'admin', Flow> {
  const t = (zh: string, english: string) => en ? english : zh
  return {
    cluster: {
      title: t('首次选路与后续请求', 'Route discovery and subsequent calls'),
      actors: [t('后端 SDK', 'Backend SDK'), 'Server', 'Worker'],
      steps: [
        [0, 1, t('首次探测 · GET /v1/capabilities', 'Discover · GET /v1/capabilities')],
        [1, 0, t('支持路由 · features.routes = true', 'features.routes = true')],
        [0, 1, t('请求路由 · 身份和 RUNBOX_TOKEN', 'Resolve identity + RUNBOX_TOKEN')],
        [1, 0, t('返回节点地址和短期 JWT', 'Worker endpoint + short-lived JWT')],
        [0, 2, t('直传文件 · PUT /v1/path', 'Upload · PUT /v1/path'), true],
        [0, 2, t('执行命令、创建任务或打开终端', 'Run a command, start a job or open a terminal')],
        [2, 0, t('返回输出、日志或终端数据', 'Output, job logs or terminal data'), true],
        [0, 2, t('下载文件 · GET /v1/path，可指定 Range', 'Download · GET /v1/path with optional Range')],
        [2, 0, t('流式返回文件内容', 'Stream file bytes'), true],
        [2, 1, t('定期上报心跳和资源用量', 'Periodic heartbeat and usage')],
      ],
    },
    transfer: {
      title: t('用户上传一份 PDF', 'Upload a PDF from a web application'),
      actors: [t('浏览器', 'Browser'), t('业务后端', 'Backend'), 'Worker'],
      steps: [
        [0, 1, t('请求上传 · 文件名和大小', 'Ask to upload a file')],
        [1, 2, t('校验用户后申请预签名 URL', 'Authorize user, then presign')],
        [2, 1, t('签发限时、单次使用的链接', 'One-use URL with expiry')],
        [1, 0, t('只返回 URL', 'Return the URL only')],
        [0, 2, t('跨域时先发送 OPTIONS 预检', 'Cross-origin preflight · OPTIONS')],
        [0, 2, t('PUT · 用签名链接直接上传 PDF 字节流', 'PUT · send the PDF directly to the signed URL'), true],
        [2, 0, t('返回上传结果 · 新建 201，覆盖 200', 'Result · 201 created or 200 replaced')],
      ],
    },
    admin: {
      title: t('Admin 登录与平台接入', 'Admin sign-in and platform access'),
      actors: [t('管理员浏览器', 'Admin browser'), 'Server (:8099/admin/)', t('平台后端', 'Platform')],
      steps: [
        [0, 1, t('使用主 RUNBOX_TOKEN 登录 /admin/', 'Sign in at /admin/ with Master RUNBOX_TOKEN')],
        [1, 0, t('会话 Cookie 和 CSRF 值', 'Session cookie and CSRF value')],
        [0, 1, t('携带会话与 CSRF 值修改空间与策略', 'Manage spaces & policies with session + CSRF')],
        [1, 0, t('返回生效值', 'Effective settings')],
        [2, 1, t('AdminClient · 主 RUNBOX_TOKEN', 'AdminClient + Master RUNBOX_TOKEN')],
        [1, 2, t('返回业务空间、节点与策略数据', 'Return space, node and policy data')],
      ],
    },
  }
}

export function CallFlow({ kind, lang }: { kind: 'cluster' | 'transfer' | 'admin', lang: 'zh' | 'en' }) {
  const markdown = asMarkdown()
  const { title, actors, steps } = diagrams(lang === 'en')[kind]
  const lines = steps.map(([from, to, label], i) =>
    (i + 1) + '. ' + actors[from] + ' → ' + actors[to] + ' · ' + label)
  if (markdown) return md`**${title}**\n\n${lines.join('\n')}\n`
  const x = (i: number) => 84 + i * 246
  const height = 55 + steps.length * 53
  return (
    <figure className="rb-flow not-prose my-6 rounded-xl border bg-fd-card">
      <figcaption>{title}</figcaption>
      <svg viewBox={'0 0 660 ' + height} aria-hidden="true">
        {actors.map((actor, i) => <g key={actor}>
          <line x1={x(i)} x2={x(i)} y1="38" y2={height - 6} stroke="currentColor" opacity=".24" strokeDasharray="4 4" />
          <rect x={x(i) - 76} width="152" y="2" height="36" rx="9" fill="currentColor" opacity=".07" />
          <text x={x(i)} y="25" fontSize="15" fontWeight="600">{actor}</text>
        </g>)}
        {steps.map(([from, to, label, stream], i) => {
          const y = 83 + i * 53
          const dir = Math.sign(to - from)
          return <g key={i} className={stream ? 'rb-stream' : ''}>
            <text x={(x(from) + x(to)) / 2} y={y - 10} fontSize="13.5">{i + 1} · {label}</text>
            <circle cx={x(from)} cy={y} r="3.2" fill="currentColor" />
            <line x1={x(from)} x2={x(to) - dir * 6} y1={y} y2={y} stroke="currentColor" strokeWidth={stream ? 2.6 : 1.2} />
            <path d={`M${x(to)} ${y}l${-10 * dir} -5v10z`} fill="currentColor" />
          </g>
        })}
      </svg>
      <ol>{steps.map(([from, to, label, stream], i) =>
        <li key={i} className={stream ? 'rb-stream' : ''}>
          <strong>{actors[from]} → {actors[to]}</strong>{label}
        </li>)}</ol>
    </figure>
  )
}
