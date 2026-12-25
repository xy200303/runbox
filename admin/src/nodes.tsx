import { useState } from 'react'
import { KeyRound, Plus, RotateCw, SlidersHorizontal } from 'lucide-react'
import { request, refresh, useAdmin } from './api'
import { command, origin } from './join'
import type { JoinOptions } from './join'
import type { Worker, Join, MigrationResult } from './types'
import { Dialog } from './components/ui/dialog'
import { Button } from './components/ui/button'
import {
  Table,
  TableBody,
  TableRow,
  TableCell,
  TableHead,
  TableHeader,
} from './components/ui/table'
import {
  Title,
  Empty,
  Pending,
  Status,
  ID,
  Confirm,
  Problem,
  CopyButton,
  useAction,
  useUI,
  useAuth,
  bytes,
  date,
} from './ui'

type Choice = {
  worker: Worker
  action: 'approve' | 'drain' | 'resume' | 'relocate' | 'migrate' | 'remove'
}
export function NodeTable({
  nodes,
  manage,
}: {
  nodes: Worker[]
  manage?: (choice: Choice) => void
}) {
  const { t } = useUI()
  if (!nodes.length)
    return (
      <Empty>
        {t(
          '尚未登记 Worker。添加节点后，这里会显示审批与心跳状态。',
          'No Workers registered. Add one to track approval and heartbeats.'
        )}
      </Empty>
    )
  return (
    <Table>
      <TableHeader>
        <TableRow>
          {[
            t('节点与地址', 'Worker'),
            t('状态', 'Status'),
            t('身份', 'Identities'),
            t('运行 / 等待', 'Running / queued'),
            t('内存', 'Memory'),
            t('上次心跳', 'Heartbeat'),
            ...(manage ? [t('操作', 'Actions')] : []),
          ].map((x) => (
            <TableHead key={x}>{x}</TableHead>
          ))}
        </TableRow>
      </TableHeader>
      <TableBody>
        {nodes.map((node) => (
          <TableRow key={node.node_id}>
            <TableCell>
              <details className="node-info">
                <summary>
                  {node.endpoint}
                  {node.local ? ' · Primary' : ''}
                </summary>
                <div>
                  <ID value={node.node_id} />
                  <br />
                  {t('数据卷', 'Volume')} <ID value={node.volume_id} />
                  <br />
                  {t('版本', 'Version')} {node.version || '—'}
                  {node.pool && (
                    <>
                      <br />
                      {t('容器池镜像', 'Pool image')} {node.pool.image} (
                      {node.pool.image_ready
                        ? t('已就绪', 'ready')
                        : node.pool.image_pulling
                          ? t('拉取中', 'pulling')
                          : t('未就绪', 'pending')}
                      {node.pool.gvisor_available ? ', gVisor' : ''})
                      <br />
                      {t('三态容器', 'Pool tiers')} shared {node.pool.shared_ready} · dedicated{' '}
                      {node.pool.dedicated_active} · ephemeral {node.pool.ephemeral_active} · warm{' '}
                      {node.pool.warm_standby}/{node.pool.warm_target}
                    </>
                  )}
                  <br />
                  {t('租约到期', 'Lease expiry')} {date(node.lease_until)}
                  {node.restore_until && (
                    <>
                      <br />
                      {t('恢复凭据到期', 'Recovery grant expiry')} {date(node.restore_until)}
                    </>
                  )}
                  <br />
                  {t('剩余空间', 'Free space')} {bytes(node.volume?.bytes_free)}
                  <br />
                  {Object.entries(node.features ?? {})
                    .filter(([, enabled]) => enabled)
                    .map(([k]) => k)
                    .join(', ')}
                </div>
              </details>
            </TableCell>
            <TableCell>
              <Status value={node.status} />
              {node.volume?.allocation_blocked && (
                <p className="warning">{t('暂停新分配', 'Allocation paused')}</p>
              )}
            </TableCell>
            <TableCell>{node.assignments}</TableCell>
            <TableCell>{node.last_heartbeat ? node.running + ' / ' + node.queued : '—'}</TableCell>
            <TableCell>
              {bytes(node.container?.memory_bytes)}
              {node.container?.memory_limit ? ' / ' + bytes(node.container.memory_limit) : ''}
            </TableCell>
            <TableCell>{date(node.last_heartbeat)}</TableCell>
            {manage && (
              <TableCell>
                {node.status === 'pending' && (
                  <button
                    className="link"
                    onClick={() => manage({ worker: node, action: 'approve' })}
                  >
                    {t('批准', 'Approve')}
                  </button>
                )}
                {['ready', 'offline', 'checking'].includes(node.status) && (
                  <button
                    className="link"
                    onClick={() => manage({ worker: node, action: 'drain' })}
                  >
                    {node.local ? t('暂停本机调度', 'Pause local') : t('排空', 'Drain')}
                  </button>
                )}
                {node.status === 'draining' &&
                  (node.last_heartbeat ? (
                    <button
                      className="link"
                      onClick={() => manage({ worker: node, action: 'resume' })}
                    >
                      {node.local ? t('开启本机调度', 'Enable local') : t('恢复调度', 'Resume')}
                    </button>
                  ) : (
                    <button
                      className="link"
                      onClick={() => manage({ worker: node, action: 'relocate' })}
                    >
                      {t('迁移或恢复', 'Recover volume')}
                    </button>
                  ))}
                {nodes.length > 1 && node.assignments > 0 && node.last_heartbeat && (
                  <button
                    className="link"
                    onClick={() => manage({ worker: node, action: 'migrate' })}
                  >
                    {t('热迁移', 'Migrate')}
                  </button>
                )}
                {!node.local && ['pending', 'draining'].includes(node.status) && (
                  <button
                    className="link text-danger"
                    disabled={node.assignments > 0}
                    onClick={() => manage({ worker: node, action: 'remove' })}
                  >
                    {t('移除', 'Remove')}
                  </button>
                )}
              </TableCell>
            )}
          </TableRow>
        ))}
      </TableBody>
    </Table>
  )
}

export function Nodes() {
  const { t } = useUI()
  const { can } = useAuth()
  const nodes = useAdmin<{ nodes: Worker[] }>('nodes', true, 15000)
  const join = useAdmin<Join>('cluster/join', true, 15000)
  const [dialog, show] = useState<'add' | 'policy' | null>(null)
  const [choice, setChoice] = useState<Choice | null>(null)
  const [filter, setFilter] = useState('')
  const current = nodes.data?.nodes ?? []
  const list = current.filter((n) =>
    [n.node_id, n.endpoint, n.volume_id, n.status].some((s) =>
      s.toLowerCase().includes(filter.toLowerCase().trim())
    )
  )
  const config = join.data
  function close() {
    show(null)
  }
  const labels = {
    approve: t('批准节点', 'Approve Worker'),
    drain: t('排空节点', 'Drain Worker'),
    resume: t('恢复调度', 'Resume placement'),
    remove: t('移除节点', 'Remove Worker'),
  }
  return (
    <>
      <Title
        title={t('集群节点', 'Cluster nodes')}
        description={t(
          '查看 Worker 的数据卷、资源和分配状态。',
          'Inspect Worker volumes, resources and placement.'
        )}
      >
        <div className="flex gap-2 flex-wrap">
          <Button variant="outline" disabled={!config} onClick={() => show('policy')}>
            <SlidersHorizontal />
            {t('加入设置', 'Join settings')}
          </Button>
          <Button disabled={!config?.enabled} onClick={() => show('add')}>
            <Plus />
            {t('添加 Worker', 'Add Worker')}
          </Button>
        </div>
      </Title>
      <Pending error={nodes.error || join.error} loading={nodes.isPending || join.isPending} />
      {config && (
        <div className="toolbar">
          <input
            type="search"
            value={filter}
            onChange={(e) => setFilter(e.target.value)}
            placeholder={t('搜索节点、地址或卷', 'Filter nodes, addresses or volumes')}
          />
          <span className="muted">
            {current.length} {t('个节点', 'nodes')} ·{' '}
            {!config.enabled
              ? t('已暂停加入', 'Registration paused')
              : config.approval === 'manual'
                ? t('人工审批', 'Manual approval')
                : t('自动批准', 'Automatic approval')}
          </span>
        </div>
      )}
      {nodes.data && (
        <section className="panel">
          {!list.length && filter ? (
            <Empty>{t('没有匹配的节点', 'No matching nodes')}</Empty>
          ) : (
            <NodeTable nodes={list} manage={can('nodes.write') ? setChoice : undefined} />
          )}
        </section>
      )}
      {choice?.action === 'relocate' && (
        <RecoverVolume worker={choice.worker} close={() => setChoice(null)} />
      )}
      {choice?.action === 'migrate' && (
        <MigrateWorkspaces
          worker={choice.worker}
          candidates={current.filter(
            (n) => n.node_id !== choice.worker.node_id && n.status === 'ready' && n.last_heartbeat
          )}
          close={() => setChoice(null)}
        />
      )}
      {choice && choice.action !== 'relocate' && choice.action !== 'migrate' && (
        <Confirm
          title={labels[choice.action]}
          close={() => setChoice(null)}
          destructive={choice.action === 'drain' || choice.action === 'remove'}
          body={
            choice.worker.endpoint +
            ' · ' +
            (choice.action === 'resume'
              ? t(
                  '确认节点健康、数据卷和 UID 正确后，重新接收新身份。',
                  'Verify volume contents, UIDs and Worker health before accepting new identities.'
                )
              : choice.action === 'drain'
                ? t(
                    '停止分配新身份，保留已有工作区。',
                    'Stop new placements and keep existing workspaces.'
                  )
                : choice.action === 'remove'
                  ? t(
                      '仅能移除没有有效租约和工作区的节点。',
                      'Only Workers without active leases or assignments can be removed.'
                    )
                  : t(
                      '检查节点与卷信息后，允许它接收工作区。',
                      'Approve this Worker to receive workspace assignments.'
                    ))
          }
          action={async () => {
            const id = encodeURIComponent(choice.worker.node_id)
            if (choice.action === 'remove') await request('nodes/' + id, 'DELETE')
            else await request('nodes/' + id + '/' + choice.action, 'POST')
            await refresh('nodes', 'audit')
          }}
        />
      )}
      {config && dialog === 'policy' && (
        <JoinSettings key={config.token_id} config={config} close={close} />
      )}
      {config && config.enabled && dialog === 'add' && (
        <AddWorker key={config.token_id} config={config} nodes={current} close={close} />
      )}
    </>
  )
}

function RecoverVolume({ worker, close }: { worker: Worker; close: () => void }) {
  const { t } = useUI()
  const { run, error, pending } = useAction()
  const [endpoint, setEndpoint] = useState(worker.endpoint)
  const [volume, setVolume] = useState('')
  const [fenced, setFenced] = useState(false)
  const [grant, setGrant] = useState<{ restore_token: string; expires_at: string }>()
  async function recover() {
    const result = await request<{ restore_token: string; expires_at: string }>(
      'nodes/' + encodeURIComponent(worker.node_id) + '/relocate',
      'POST',
      { volume_id: volume, endpoint: origin(endpoint), source_fenced: fenced }
    )
    setGrant(result)
    await refresh('nodes', 'audit')
  }
  return (
    <Dialog
      title={t('迁移或恢复数据卷', 'Recover volume')}
      onClose={close}
      closeLabel={t('关闭', 'Close')}
    >
      {grant ? (
        <>
          <p>
            {t(
              '将下方凭据作为 RUNBOX_RESTORE_TOKEN 注入目标 Worker，移除原加入凭据。挂载已核对的原卷后启动。',
              'Mount the verified volume and start the destination Worker with RUNBOX_RESTORE_TOKEN. Remove the join credential.'
            )}
          </p>
          <div className="secret-output">
            <code>{grant.restore_token}</code>
            <CopyButton text={grant.restore_token} />
          </div>
          <p>
            {t('仅显示一次，过期时间', 'Shown once. Expires')} {date(grant.expires_at)}
          </p>
          <p>
            {t(
              '首次心跳成功后移除恢复凭据，确认策略同步后恢复调度。',
              'Remove the recovery credential after the first heartbeat. Resume placement once policies are in sync.'
            )}
          </p>
        </>
      ) : (
        <>
          <p className="warning">
            {t(
              '先停止源 Worker 并隔离其存储访问。等待租约到期至少 5 秒。此操作撤销原节点凭据，文件需自行离线迁移。',
              'Stop the old Worker and fence its storage. Wait five seconds past lease expiry. This revokes its credentials. Transfer the volume offline.'
            )}
          </p>
          {worker.lease_until && (
            <p>
              {t('原租约到期', 'Source lease expires')} {date(worker.lease_until)}
            </p>
          )}
          <label>
            {t('目标 Worker 地址', 'Destination HTTPS origin')}
            <input type="url" value={endpoint} onChange={(e) => setEndpoint(e.target.value)} />
          </label>
          <label>
            {t('输入卷标识确认', 'Enter volume ID to confirm')} <code>{worker.volume_id}</code>
            <input autoComplete="off" value={volume} onChange={(e) => setVolume(e.target.value)} />
          </label>
          <label className="check">
            <input type="checkbox" checked={fenced} onChange={(e) => setFenced(e.target.checked)} />
            {t('已确认源端无法再写入此卷', 'I have fenced the source from the volume')}
          </label>
          <Button
            disabled={pending || !fenced || volume !== worker.volume_id || !endpoint}
            onClick={() => void run(recover)}
          >
            {t('签发一次性恢复凭据', 'Issue one-time recovery token')}
          </Button>
        </>
      )}
      <Problem error={error} />
    </Dialog>
  )
}

function MigrateWorkspaces({
  worker,
  candidates,
  close,
}: {
  worker: Worker
  candidates: Worker[]
  close: () => void
}) {
  const { t } = useUI()
  const { run, error, pending } = useAction()
  const [target, setTarget] = useState(candidates[0]?.node_id ?? '')
  const [namespace, setNamespace] = useState('')
  const [identityHash, setIdentityHash] = useState('')
  const [done, setDone] = useState<MigrationResult | null>(null)
  async function migrate() {
    const result = await request<MigrationResult>(
      'nodes/' + encodeURIComponent(worker.node_id) + '/migrate',
      'POST',
      {
        target_node_id: target,
        ...(namespace.trim() ? { namespace: namespace.trim() } : {}),
        ...(identityHash.trim() ? { identity_hash: identityHash.trim() } : {}),
      }
    )
    setDone(result)
    await refresh('nodes', 'identities', 'audit')
  }
  return (
    <Dialog
      title={t('在线迁移工作区', 'Live workspace migration')}
      description={t(
        '排空目标工作区在途容器后，宿主机点对点流式传输文件并原子切换路由。',
        'Drains active containers, streams workspace archives host-to-host and switches routing atomically.'
      )}
      onClose={close}
      closeLabel={t('关闭', 'Close')}
    >
      {done ? (
        <p role="status">
          {t('已迁移工作区数量：', 'Migrated workspaces: ')}
          <strong>{done.moved}</strong> ({bytes(done.bytes)})
        </p>
      ) : (
        <div className="grid gap-4">
          <label>
            {t('源宿主机', 'Source host')}
            <input readOnly value={worker.endpoint + ' (' + worker.node_id + ')'} />
          </label>
          <label>
            {t('目标宿主机', 'Destination host')}
            <select value={target} onChange={(e) => setTarget(e.target.value)}>
              {candidates.map((n) => (
                <option key={n.node_id} value={n.node_id}>
                  {n.endpoint} ({n.node_id})
                </option>
              ))}
            </select>
          </label>
          <label>
            {t('按命名空间筛选（可选）', 'Filter by namespace (optional)')}
            <input
              value={namespace}
              maxLength={128}
              placeholder={t('留空迁移全部命名空间', 'Leave empty for all namespaces')}
              onChange={(e) => setNamespace(e.target.value)}
            />
          </label>
          <label>
            {t('指定单身份哈希（可选）', 'Single identity hash (optional)')}
            <input
              value={identityHash}
              maxLength={64}
              placeholder={t('64 位十六进制哈希', '64-character hex digest')}
              onChange={(e) => setIdentityHash(e.target.value)}
            />
          </label>
          <Button
            disabled={
              pending ||
              !target ||
              (Boolean(identityHash.trim()) && !/^[0-9a-f]{64}$/.test(identityHash.trim()))
            }
            onClick={() => void run(migrate)}
          >
            {t('开始流式热迁移', 'Start live migration')}
          </Button>
        </div>
      )}
      <Problem error={error} />
    </Dialog>
  )
}

async function reveal(config: Join) {
  const value = await request<{ token_id: string; join_token: string }>(
    'cluster/join/reveal',
    'POST'
  )
  if (value.token_id !== config.token_id) {
    void refresh('cluster/join')
    throw new Error('Join token changed')
  }
  return value.join_token
}

function JoinSettings({ config, close }: { config: Join; close: () => void }) {
  const { can } = useAuth()
  const { t } = useUI()
  const { run, error, pending } = useAction()
  const [secret, hold] = useState('')
  const [rotate, ask] = useState(false)
  async function patch(body: Partial<Join>) {
    hold('')
    await request('cluster/join', 'PATCH', body)
    await refresh('cluster/join', 'audit')
  }
  return (
    <Dialog title={t('加入设置', 'Join settings')} onClose={close} closeLabel={t('关闭', 'Close')}>
      <label>
        Controller
        <input readOnly value={config.controller_url} />
      </label>
      <label className="check">
        <input
          type="checkbox"
          checked={config.enabled}
          disabled={!can('join.configure') || pending}
          onChange={(e) => void run(() => patch({ enabled: e.target.checked }))}
        />
        {t('允许新 Worker 注册', 'Accept new Workers')}
      </label>
      <label>
        {t('审批方式', 'Approval')}
        <select
          disabled={!can('join.configure') || pending}
          value={config.approval}
          onChange={(e) => void run(() => patch({ approval: e.target.value as Join['approval'] }))}
        >
          <option value="manual">{t('人工审批', 'Manual approval')}</option>
          <option value="auto">{t('自动批准', 'Automatic approval')}</option>
        </select>
      </label>
      <div>
        <label>Join Token</label>
        <ID value={config.token_id} />
      </div>
      <div className="flex flex-wrap gap-2">
        {can('join.reveal') && (
          <Button
            variant="outline"
            disabled={pending || !config.can_reveal}
            onClick={() => void run(async () => hold(secret ? '' : await reveal(config)))}
          >
            <KeyRound />
            {secret ? t('隐藏', 'Hide') : t('显示原文', 'Reveal token')}
          </Button>
        )}
        {can('join.rotate') && (
          <Button
            variant="outline"
            onClick={() => {
              hold('')
              ask(true)
            }}
          >
            <RotateCw />
            {t('轮换', 'Rotate')}
          </Button>
        )}
      </div>
      {secret && (
        <div className="secret-output">
          <code>{secret}</code>
          <CopyButton text={secret} />
        </div>
      )}
      {!config.can_reveal && can('join.reveal') && (
        <p className="warning">
          {t(
            '加入密钥不可用，请检查 Controller 配置。',
            'Join key unavailable. Check the Controller configuration.'
          )}
        </p>
      )}
      <Problem error={error} />
      {rotate && (
        <Confirm
          close={() => ask(false)}
          title={t('轮换 Join Token', 'Rotate Join Token')}
          body={t(
            '已登记节点继续运行。之前生成的加入命令将失效。',
            'Registered Workers will keep running. Previous join commands will expire.'
          )}
          action={async () => {
            await request('cluster/join/rotate', 'POST')
            await refresh('cluster/join', 'audit')
          }}
        />
      )}
    </Dialog>
  )
}

function AddWorker({ config, nodes, close }: { config: Join; nodes: Worker[]; close: () => void }) {
  const { session } = useAuth()
  const { t } = useUI()
  const [opts, set] = useState<JoinOptions>(() => ({
    mode: session.role === 'primary' ? 'package' : 'docker',
    endpoint: '',
    name: 'runbox-worker-' + crypto.randomUUID().slice(0, 8),
    image: 'full',
    port: 8099,
    memory: 2048,
    cpus: 2,
    pids: 256,
  }))
  const [include, choose] = useState(config.can_reveal)
  const [result, save] = useState<{ cmd: string; endpoint: string; known: Set<string> } | null>(
    null
  )
  const { run, pending, error } = useAction()
  const fields = [
    ['port', t('主机端口', 'Host port')],
    ['memory', t('内存 MiB', 'Memory MiB')],
    ['cpus', 'CPU'],
    ['pids', t('进程数', 'PIDs')],
  ] as const
  const registered = result
    ? nodes.filter(
        (n) => !result.known.has(n.node_id) && (!result.endpoint || result.endpoint === n.endpoint)
      )
    : []
  function update(patch: Partial<JoinOptions>) {
    save(null)
    set({ ...opts, ...patch })
  }
  async function generate() {
    let endpoint = ''
    try {
      command(config.controller_url, session.version, opts)
      if (opts.endpoint) endpoint = origin(opts.endpoint)
    } catch {
      throw new Error(
        t(
          '请检查 HTTPS 地址、容器名、版本和资源参数。',
          'Check HTTPS origins, container name, version and resources.'
        )
      )
    }
    if (nodes.some((n) => n.endpoint === endpoint))
      throw new Error(t('此地址已经登记。', 'This address is already registered.'))
    const secret = include ? await reveal(config) : undefined
    save({
      cmd: command(config.controller_url, session.version, opts, secret),
      endpoint,
      known: new Set(nodes.map((n) => n.node_id)),
    })
  }
  return (
    <Dialog
      wide
      title={t('添加 Worker', 'Add Worker')}
      closeLabel={t('关闭', 'Close')}
      onClose={close}
      description={t(
        '在目标主机上执行生成的命令。Docker 模式需要反向代理提供 HTTPS 入口。',
        'Run the command on the target host. Docker mode expects an HTTPS reverse proxy.'
      )}
    >
      <form
        className="grid gap-4"
        onSubmit={(e) => {
          e.preventDefault()
          void run(generate)
        }}
      >
        <fieldset className="grid gap-4" disabled={pending}>
          <label>
            Controller
            <input value={config.controller_url} readOnly />
          </label>
          <label>
            {t('Worker 地址', 'Worker URL')}
            <input
              type="url"
              placeholder="https://worker.example.com"
              value={opts.endpoint}
              onChange={(e) => update({ endpoint: e.target.value })}
            />
          </label>
          {!opts.endpoint && (
            <p className="hint">
              {t(
                '留空时从目标主机继承 RUNBOX_ADVERTISE_URL。',
                'Leave empty to inherit RUNBOX_ADVERTISE_URL on the host.'
              )}
            </p>
          )}
          <label>
            {t('启动方式', 'Launch method')}
            <select
              value={opts.mode}
              onChange={(e) => update({ mode: e.target.value as JoinOptions['mode'] })}
            >
              <option value="package">
                {t('系统包服务 (runbox join)', 'System package (runbox join)')}
              </option>
              <option value="docker">Docker</option>
              <option value="native">{t('直接启动 runboxd', 'Local runboxd')}</option>
            </select>
          </label>
          {opts.mode === 'docker' && (
            <details>
              <summary>{t('镜像、端口与资源', 'Image, port and resources')}</summary>
              <div className="grid grid-cols-2 gap-3 pt-3">
                <label>
                  {t('镜像', 'Image')}
                  <select
                    value={opts.image}
                    onChange={(e) => update({ image: e.target.value as JoinOptions['image'] })}
                  >
                    {['full', 'minimal', 'toolbox'].map((x) => (
                      <option key={x}>{x}</option>
                    ))}
                  </select>
                </label>
                <label>
                  {t('容器名称', 'Container name')}
                  <input value={opts.name} onChange={(e) => update({ name: e.target.value })} />
                </label>
                {fields.map(([k, label]) => (
                  <label key={k}>
                    {label}
                    <input
                      type="number"
                      required
                      min={k === 'cpus' ? 0.01 : 1}
                      max={k === 'port' ? 65535 : undefined}
                      step={k === 'cpus' ? 0.01 : 1}
                      value={opts[k] || ''}
                      onChange={(e) => update({ [k]: Number(e.target.value) })}
                    />
                  </label>
                ))}
              </div>
            </details>
          )}
          <label className="check">
            <input
              disabled={!config.can_reveal}
              type="checkbox"
              checked={include}
              onChange={(e) => {
                save(null)
                choose(e.target.checked)
              }}
            />
            {t('在命令中包含 Join Token', 'Include Join Token in command')}
          </label>
          <p className="hint">
            {include
              ? t(
                  '命令含有凭据，执行后请清理剪贴板和命令历史。',
                  'Clear clipboard and shell history after using this credential.'
                )
              : t(
                  '由编排平台注入 RUNBOX_JOIN_TOKEN。',
                  'Provide RUNBOX_JOIN_TOKEN through the orchestrator.'
                )}
          </p>
        </fieldset>
        <Problem error={error} />
        <div className="actions">
          {result && <CopyButton text={result.cmd} label={t('复制命令', 'Copy command')} />}
          <Button disabled={pending} type="submit">
            {t('生成加入命令', 'Generate command')}
          </Button>
        </div>
      </form>
      {result && (
        <>
          <pre className="command">{result.cmd}</pre>
          {registered.length ? (
            registered.map((n) => (
              <div key={n.node_id} className="flex items-center justify-between gap-2 flex-wrap">
                <span>{n.endpoint}</span>
                <ID value={n.node_id} />
                <Status value={n.status} />
              </div>
            ))
          ) : (
            <p className="muted" role="status">
              {t('等待 Worker 注册…', 'Waiting for Worker registration…')}
            </p>
          )}
        </>
      )}
    </Dialog>
  )
}
