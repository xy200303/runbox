import { useMemo, useState, type ReactNode } from 'react'
import { ChevronDown, KeyRound, Plus, RotateCw, SlidersHorizontal } from 'lucide-react'
import { toast } from 'sonner'
import type { ColumnDef } from '@tanstack/react-table'
import { request, refresh, useAdmin } from './api'
import { command, origin } from './join'
import type { JoinOptions } from './join'
import type { Worker, Join, MigrationResult } from './types'
import { DataTable, RecordDetails, RecordId } from './components/data-table'
import { Field, FormDialog } from './components/modals'
import { Button } from './components/ui/button'
import { Checkbox } from './components/ui/checkbox'
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from './components/ui/collapsible'
import { Input } from './components/ui/input'
import { Select } from './components/ui/select'
import { Status, Confirm, CopyButton, useAction, useUI, useAuth, bytes, date } from './ui'

type Choice = {
  worker: Worker
  action: 'approve' | 'drain' | 'resume' | 'migrate' | 'remove'
}

export function NodeTable({
  title,
  headingLevel = 'h1',
  nodes,
  manage,
  loading = false,
  error = null,
  onRefresh,
  actions,
  filters,
}: {
  title: string
  headingLevel?: 'h1' | 'h2'
  nodes: Worker[]
  manage?: (choice: Choice) => void
  loading?: boolean
  error?: string | null
  onRefresh?: () => void
  actions?: ReactNode
  filters?: ReactNode
}) {
  const { t } = useUI()

  const columns = useMemo<ColumnDef<Worker>[]>(() => {
    const cols: ColumnDef<Worker>[] = [
      {
        header: t('节点地址', 'Endpoint'),
        accessorKey: 'endpoint',
        size: 230,
        cell: ({ row: { original: node } }) => (
          <div>
            <strong className="font-medium">
              {node.endpoint}
              {node.local ? ' · Primary' : ''}
            </strong>
            <div className="mt-0.5">
              <RecordId label="Node ID" value={node.node_id} />
            </div>
          </div>
        ),
      },
      {
        header: t('状态', 'Status'),
        accessorKey: 'status',
        size: 120,
        cell: ({ row: { original: node } }) => (
          <div>
            <Status value={node.status} />
            {node.volume?.allocation_blocked && (
              <div className="mt-0.5 text-xs text-warning">{t('暂停分配', 'Paused')}</div>
            )}
          </div>
        ),
      },
      {
        header: t('工作区', 'Workspaces'),
        accessorKey: 'assignments',
        size: 100,
        meta: { align: 'right' },
      },
      {
        header: t('执行中 / 等待', 'Running / waiting'),
        id: 'load',
        size: 120,
        meta: { align: 'right' },
        cell: ({ row: { original: node } }) =>
          node.last_heartbeat ? `${node.running} / ${node.queued}` : '—',
      },
      {
        header: t('服务容器内存', 'Service memory'),
        id: 'memory',
        size: 155,
        cell: ({ row: { original: node } }) =>
          node.container?.memory_bytes == null
            ? t('未采集', 'No sample')
            : bytes(node.container.memory_bytes) +
              (node.container?.memory_limit ? ' / ' + bytes(node.container.memory_limit) : ''),
      },
      {
        header: t('最近上报', 'Last report'),
        accessorKey: 'last_heartbeat',
        size: 155,
        cell: ({ row }) => date(row.original.last_heartbeat),
      },
      {
        header: t('操作', 'Actions'),
        id: 'actions',
        size: manage ? 220 : 95,
        enableHiding: false,
        cell: ({ row: { original: node } }) => (
          <div className="flex flex-wrap items-center gap-3">
            {manage && node.status === 'pending' && (
              <Button
                variant="link"
                size="link"
                onClick={() => manage({ worker: node, action: 'approve' })}
              >
                {t('批准', 'Approve')}
              </Button>
            )}
            {manage && ['ready', 'offline', 'checking'].includes(node.status) && (
              <Button
                variant="link"
                size="link"
                onClick={() => manage({ worker: node, action: 'drain' })}
              >
                {node.local ? t('暂停本机调度', 'Pause local') : t('排空', 'Drain')}
              </Button>
            )}
            {manage && node.status === 'draining' && node.last_heartbeat && (
              <Button
                variant="link"
                size="link"
                onClick={() => manage({ worker: node, action: 'resume' })}
              >
                {node.local ? t('开启本机调度', 'Enable local') : t('恢复调度', 'Resume')}
              </Button>
            )}
            {manage && nodes.length > 1 && node.assignments > 0 && node.last_heartbeat && (
              <Button
                variant="link"
                size="link"
                onClick={() => manage({ worker: node, action: 'migrate' })}
              >
                {t('热迁移', 'Migrate')}
              </Button>
            )}
            {manage && !node.local && ['pending', 'draining'].includes(node.status) && (
              <Button
                variant="link"
                size="link"
                className="text-destructive"
                disabled={node.assignments > 0}
                onClick={() => manage({ worker: node, action: 'remove' })}
              >
                {t('移除', 'Remove')}
              </Button>
            )}
            <RecordDetails
              title={node.endpoint}
              fields={[
                [
                  t('节点编号', 'Node ID'),
                  <RecordId key="nid" full label="Node ID" value={node.node_id} />,
                ],
                [
                  t('数据卷', 'Volume'),
                  <RecordId key="vid" full label="Volume" value={node.volume_id} />,
                ],
                [t('版本', 'Version'), node.version || '—'],
                [t('状态', 'Status'), <Status key="st" value={node.status} />],
                [
                  t('沙箱容器', 'Sandboxes'),
                  node.pool
                    ? [
                        t('共享 ', 'Shared ') + node.pool.shared_ready,
                        t('独享 ', 'Dedicated ') + node.pool.dedicated_active,
                        t('一次性 ', 'One-shot ') + node.pool.ephemeral_active,
                        t('预热待用 ', 'Standby ') + node.pool.warm_standby,
                      ].join(' · ')
                    : '—',
                ],
                [
                  t('剩余磁盘', 'Free disk'),
                  node.volume?.available && node.volume.bytes_total
                    ? bytes(node.volume.bytes_free)
                    : t('未采集', 'No sample'),
                ],
                [t('租约到期', 'Lease'), date(node.lease_until)],
              ]}
            />
          </div>
        ),
      },
    ]
    return cols
  }, [manage, nodes.length, t])

  return (
    <DataTable<Worker>
      title={title}
      headingLevel={headingLevel}
      rowKey="node_id"
      data={nodes}
      columns={columns}
      loading={loading}
      error={error}
      onRefresh={onRefresh}
      actions={actions}
      filters={filters}
      exportFileName={manage ? 'runbox_nodes' : undefined}
      emptyText={t('暂无工作节点', 'No worker nodes')}
    />
  )
}

export function Nodes() {
  const { t } = useUI()
  const { can, cluster } = useAuth()
  const nodes = useAdmin<{ nodes: Worker[] }>('nodes', cluster, 15000)
  const join = useAdmin<Join>('cluster/join', cluster, 15000)
  const [dialog, show] = useState<'add' | 'policy' | null>(null)
  const [choice, setChoice] = useState<Choice | null>(null)
  const [filter, setFilter] = useState('')

  if (!cluster) {
    const promoteCmd = `runbox cluster init --advertise ${location.origin} --restart`
    return (
      <section className="grid gap-4 rounded-2xl border border-solid border-border/85 bg-card p-5 shadow-[0_1px_3px_rgb(15_23_42/0.03)]">
        <div>
          <h1 className="m-0 text-lg font-semibold tracking-tight">
            {t('集群节点', 'Cluster Nodes')}
          </h1>
          <p className="mt-1 mb-0 text-[0.8125rem] text-muted-foreground">
            {t(
              '当前为单机模式。在宿主机执行以下命令可切换为集群主节点：',
              'Single-host mode. Run this command on the host to accept Worker nodes:'
            )}
          </p>
        </div>
        <div className="secret-output">
          <code>{promoteCmd}</code>
          <CopyButton text={promoteCmd} />
        </div>
      </section>
    )
  }

  const current = nodes.data?.nodes ?? []
  const kw = filter.trim().toLowerCase()
  const list = current.filter(
    (n) =>
      !kw ||
      [n.node_id, n.endpoint, n.volume_id, n.status].some((s) => s.toLowerCase().includes(kw))
  )
  const config = join.data
  const labels = {
    approve: t('批准节点', 'Approve Worker'),
    drain: t('排空节点', 'Drain Worker'),
    resume: t('恢复调度', 'Resume placement'),
    remove: t('移除节点', 'Remove Worker'),
  }

  return (
    <>
      <div className="flex flex-wrap items-center gap-x-6 gap-y-2 text-sm">
        <b>
          {t('可接收新工作区 ', 'Accepting new workspaces ')}
          {
            current.filter((n) => n.status === 'ready' && !n.volume?.allocation_blocked).length
          } / {current.length}
        </b>
        <span className="text-muted-foreground">
          {t(
            '暂停调度后，已有工作区仍留在原节点。迁移可以将它们移到其他节点。',
            'Pausing placement keeps existing workspaces on the node. Migrate them to move them elsewhere.'
          )}
        </span>
      </div>
      <NodeTable
        title={t('集群节点', 'Cluster nodes')}
        nodes={list}
        manage={can('nodes.write') ? setChoice : undefined}
        loading={nodes.isPending || join.isPending}
        error={
          nodes.error instanceof Error
            ? nodes.error.message
            : join.error instanceof Error
              ? join.error.message
              : null
        }
        onRefresh={() => void refresh('nodes', 'cluster/join')}
        actions={
          <div className="flex flex-wrap items-center gap-2">
            <Button variant="outline" disabled={!config} onClick={() => show('policy')}>
              <SlidersHorizontal />
              {t('加入设置', 'Join settings')}
            </Button>
            <Button disabled={!config?.enabled} onClick={() => show('add')}>
              <Plus />
              {t('添加 Worker', 'Add Worker')}
            </Button>
          </div>
        }
        filters={
          <div className="flex flex-wrap items-center gap-3">
            <Input
              type="search"
              value={filter}
              onChange={(e) => setFilter(e.target.value)}
              className="w-64 max-w-full pointer-fine:h-9"
              placeholder={t('搜索节点地址或编号', 'Search endpoint or node ID')}
            />
            {config && (
              <span className="text-xs text-muted-foreground">
                {!config.enabled
                  ? t('已暂停注册', 'Registration paused')
                  : config.approval === 'manual'
                    ? t('人工审批', 'Manual approval')
                    : t('自动批准', 'Auto approval')}
              </span>
            )}
          </div>
        }
      />

      {choice?.action === 'migrate' && (
        <MigrateWorkspaces
          worker={choice.worker}
          candidates={current.filter(
            (n) => n.node_id !== choice.worker.node_id && n.status === 'ready' && n.last_heartbeat
          )}
          close={() => setChoice(null)}
        />
      )}
      {choice && choice.action !== 'migrate' && (
        <Confirm
          title={labels[choice.action]}
          close={() => setChoice(null)}
          destructive={choice.action === 'drain' || choice.action === 'remove'}
          body={
            choice.worker.endpoint +
            ' · ' +
            (choice.action === 'resume'
              ? t('恢复接收新工作区。', 'Resume accepting new workspaces.')
              : choice.action === 'drain'
                ? t('停止分配新工作区，已有工作区保留。', 'Stop new placements; keep existing.')
                : choice.action === 'remove'
                  ? t('移除无工作区租约的节点。', 'Remove unassigned node.')
                  : t('批准该节点参与工作区调度。', 'Allow this node to accept workspaces.'))
          }
          action={async () => {
            const id = encodeURIComponent(choice.worker.node_id)
            if (choice.action === 'remove') await request('nodes/' + id, 'DELETE')
            else await request('nodes/' + id + '/' + choice.action, 'POST')
            toast.success(t('节点状态已更新', 'Node updated'))
            await refresh('nodes', 'audit')
          }}
        />
      )}
      {config && dialog === 'policy' && (
        <JoinSettings key={config.token_id} config={config} close={() => show(null)} />
      )}
      {config && config.enabled && dialog === 'add' && (
        <AddWorker key={config.token_id} config={config} nodes={current} close={() => show(null)} />
      )}
    </>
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
  const { run, pending } = useAction()
  const [target, setTarget] = useState(candidates[0]?.node_id ?? '')
  const [namespace, setNamespace] = useState('')
  const [identityHash, setIdentityHash] = useState('')
  const [done, setDone] = useState<MigrationResult | null>(null)
  const invalidHash = Boolean(identityHash.trim()) && !/^[0-9a-f]{64}$/.test(identityHash.trim())

  return (
    <FormDialog
      title={t('在线迁移工作区', 'Live migration')}
      onClose={close}
      busy={pending}
      disabled={!target || invalidHash}
      submitLabel={t('开始迁移', 'Start migration')}
      onSubmit={
        done
          ? undefined
          : (e) => {
              e.preventDefault()
              void run(async () => {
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
                toast.success(
                  t(`已迁移 ${result.moved} 个工作区`, `Migrated ${result.moved} workspaces`)
                )
                await refresh('nodes', 'identities', 'audit')
              })
            }
      }
    >
      {done ? (
        <p role="status" className="text-sm">
          {t('已迁移工作区：', 'Migrated workspaces: ')}
          <strong>{done.moved}</strong> ({bytes(done.bytes)})
        </p>
      ) : (
        <>
          <Field id="mig-src" label={t('源节点', 'Source')}>
            <Input id="mig-src" readOnly value={`${worker.endpoint} (${worker.node_id})`} />
          </Field>
          <Field id="mig-dst" label={t('目标节点', 'Destination')}>
            <Select
              id="mig-dst"
              aria-label={t('目标节点', 'Destination')}
              value={target}
              onValueChange={setTarget}
              options={candidates.map((n) => ({
                value: n.node_id,
                label: `${n.endpoint} (${n.node_id})`,
              }))}
            />
          </Field>
          <Field id="mig-ns" label={t('命名空间（可选）', 'Namespace (optional)')}>
            <Input
              id="mig-ns"
              value={namespace}
              maxLength={128}
              placeholder={t('留空迁移全部', 'All namespaces')}
              onChange={(e) => setNamespace(e.target.value)}
            />
          </Field>
          <Field id="mig-hash" label={t('工作区哈希（可选）', 'Workspace hash (optional)')}>
            <Input
              id="mig-hash"
              value={identityHash}
              maxLength={64}
              aria-invalid={invalidHash}
              placeholder={t('64 位十六进制哈希', '64-char hex digest')}
              onChange={(e) => setIdentityHash(e.target.value)}
            />
          </Field>
        </>
      )}
    </FormDialog>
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
  const { run, pending } = useAction()
  const [secret, hold] = useState('')
  const [rotate, ask] = useState(false)
  async function patch(body: Partial<Join>) {
    hold('')
    await request('cluster/join', 'PATCH', body)
    await refresh('cluster/join', 'audit')
  }
  return (
    <FormDialog title={t('加入设置', 'Join settings')} onClose={close}>
      <Field id="join-ctrl" label="Controller">
        <Input id="join-ctrl" readOnly value={config.controller_url} />
      </Field>
      <label className="flex cursor-pointer items-center gap-2 text-sm text-foreground">
        <Checkbox
          checked={config.enabled}
          disabled={!can('join.configure') || pending}
          onCheckedChange={(val) => void run(() => patch({ enabled: val === true }))}
        />
        <span>{t('允许新节点注册', 'Accept new Workers')}</span>
      </label>
      <Field id="join-approval" label={t('审批方式', 'Approval')}>
        <Select
          id="join-approval"
          aria-label={t('审批方式', 'Approval')}
          disabled={!can('join.configure') || pending}
          value={config.approval}
          onValueChange={(val) => void run(() => patch({ approval: val as Join['approval'] }))}
          options={[
            { value: 'manual', label: t('人工审批', 'Manual approval') },
            { value: 'auto', label: t('自动批准', 'Automatic approval') },
          ]}
        />
      </Field>
      <div className="grid gap-1.5">
        <span className="text-[0.84375rem] font-medium">Join Token</span>
        <RecordId label="Join Token" value={config.token_id} />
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
      {rotate && (
        <Confirm
          close={() => ask(false)}
          title={t('轮换 Join Token', 'Rotate Join Token')}
          body={t(
            '已接入节点不受影响，旧加入命令失效。',
            'Existing nodes stay active; old join commands expire.'
          )}
          action={async () => {
            await request('cluster/join/rotate', 'POST')
            toast.success(t('Join Token 已轮换', 'Join Token rotated'))
            await refresh('cluster/join', 'audit')
          }}
        />
      )}
    </FormDialog>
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
  const [dockerOpen, setDockerOpen] = useState(false)
  const [result, save] = useState<{ cmd: string; endpoint: string; known: Set<string> } | null>(
    null
  )
  const { run, pending } = useAction()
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
      throw new Error(t('请检查 HTTPS 地址和资源参数。', 'Check HTTPS origin and resource values.'))
    }
    if (nodes.some((n) => n.endpoint === endpoint))
      throw new Error(t('此地址已登记。', 'Endpoint already registered.'))
    const secret = include ? await reveal(config) : undefined
    save({
      cmd: command(config.controller_url, session.version, opts, secret),
      endpoint,
      known: new Set(nodes.map((n) => n.node_id)),
    })
  }

  return (
    <FormDialog
      wide
      title={t('添加 Worker', 'Add Worker')}
      onClose={close}
      busy={pending}
      onSubmit={(e) => {
        e.preventDefault()
        void run(generate)
      }}
      footer={
        <div className="flex shrink-0 flex-wrap justify-end gap-3 border-0 border-t border-solid border-border/70 bg-popover px-6 py-3.5">
          {result && <CopyButton text={result.cmd} label={t('复制命令', 'Copy command')} />}
          <Button type="submit" disabled={pending}>
            {t('生成加入命令', 'Generate command')}
          </Button>
        </div>
      }
    >
      <Field id="add-ctrl" label="Controller">
        <Input id="add-ctrl" value={config.controller_url} readOnly />
      </Field>
      <Field id="add-url" label={t('Worker 地址', 'Worker URL')}>
        <Input
          id="add-url"
          type="url"
          disabled={pending}
          placeholder="https://worker.example.com"
          value={opts.endpoint}
          onChange={(e) => update({ endpoint: e.target.value })}
        />
      </Field>
      <Field id="add-mode" label={t('启动方式', 'Launch method')}>
        <Select
          id="add-mode"
          aria-label={t('启动方式', 'Launch method')}
          disabled={pending}
          value={opts.mode}
          onValueChange={(val) => update({ mode: val as JoinOptions['mode'] })}
          options={[
            {
              value: 'package',
              label: t('系统包服务 (runbox join)', 'System package (runbox join)'),
            },
            { value: 'docker', label: 'Docker' },
            { value: 'native', label: t('直接启动 runboxd', 'Local runboxd') },
          ]}
        />
      </Field>

      {opts.mode === 'docker' && (
        <Collapsible open={dockerOpen} onOpenChange={setDockerOpen} className="group/dk">
          <CollapsibleTrigger className="flex w-full cursor-pointer items-center justify-between rounded-lg border-0 bg-muted/50 px-3 py-2 text-left font-sans text-[0.8125rem] font-medium text-foreground outline-none hover:bg-muted">
            <span>{t('镜像与资源参数', 'Image & resources')}</span>
            <ChevronDown className="size-4 text-muted-foreground transition-transform duration-150 group-data-[open]/dk:rotate-180" />
          </CollapsibleTrigger>
          <CollapsibleContent>
            <div className="grid grid-cols-2 gap-3 pt-3">
              <Field id="add-img" label={t('镜像', 'Image')}>
                <Select
                  id="add-img"
                  aria-label={t('镜像', 'Image')}
                  value={opts.image}
                  onValueChange={(val) => update({ image: val as JoinOptions['image'] })}
                  options={['full', 'minimal', 'toolbox'].map((x) => ({ value: x, label: x }))}
                />
              </Field>
              <Field id="add-name" label={t('容器名称', 'Container name')}>
                <Input
                  id="add-name"
                  value={opts.name}
                  onChange={(e) => update({ name: e.target.value })}
                />
              </Field>
              {fields.map(([k, label]) => (
                <Field key={k} id={`add-${k}`} label={label}>
                  <Input
                    id={`add-${k}`}
                    type="number"
                    required
                    min={k === 'cpus' ? 0.01 : 1}
                    max={k === 'port' ? 65535 : undefined}
                    step={k === 'cpus' ? 0.01 : 1}
                    value={opts[k] || ''}
                    onChange={(e) => update({ [k]: Number(e.target.value) })}
                  />
                </Field>
              ))}
            </div>
          </CollapsibleContent>
        </Collapsible>
      )}

      <label className="flex cursor-pointer items-center gap-2 text-sm text-foreground">
        <Checkbox
          disabled={!config.can_reveal}
          checked={include}
          onCheckedChange={(val) => {
            save(null)
            choose(val === true)
          }}
        />
        <span>{t('在命令中包含 Join Token', 'Include Join Token in command')}</span>
      </label>

      {result && (
        <div className="grid gap-3">
          <pre className="command">{result.cmd}</pre>
          {registered.length ? (
            registered.map((n) => (
              <div
                key={n.node_id}
                className="flex flex-wrap items-center justify-between gap-2 text-sm"
              >
                <span>{n.endpoint}</span>
                <RecordId label="Node ID" value={n.node_id} />
                <Status value={n.status} />
              </div>
            ))
          ) : (
            <p className="m-0 text-xs text-muted-foreground" role="status">
              {t('等待节点连接…', 'Waiting for Worker registration…')}
            </p>
          )}
        </div>
      )}
    </FormDialog>
  )
}
