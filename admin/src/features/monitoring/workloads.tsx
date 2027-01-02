import { useMemo, useState } from 'react'
import { DirectoryPage } from '@/features/files/directory'
import { duration } from './insights'
import { CircleAlert } from 'lucide-react'
import { toast } from 'sonner'
import type { ColumnDef } from '@tanstack/react-table'
import { PolicyButton } from '@/features/settings/policy'
import { DataTable, RecordId } from '@/components/data-table'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Select } from '@/components/ui/select'
import { useAdmin, request, refresh } from '@/api'
import type { Task, Identity, Namespace, Overview } from '@/types'
import { useUI, useAuth, useGroupScope, Confirm, Status, terminationLabel, date } from '@/ui'

function scopedFilter(group?: string, ns?: string) {
  const params = new URLSearchParams()
  if (group) params.set('group', group)
  if (ns !== undefined) params.set('namespace', ns)
  const str = params.toString()
  return str ? '?' + str : ''
}

export function PartialNotice() {
  const { t } = useUI()
  return (
    <div
      role="status"
      className="flex items-center gap-2 rounded-xl border border-solid border-warning/20 bg-warning/10 px-3.5 py-2 text-sm text-warning"
    >
      <CircleAlert className="size-4 shrink-0" />
      <span>
        {t(
          '部分节点或容器暂未上报，数据可能不完整。',
          'Missing samples from some nodes or containers.'
        )}
      </span>
    </div>
  )
}

export function Tasks({ compact = false, ns }: { compact?: boolean; ns?: string }) {
  const { t } = useUI()
  const { can, cluster } = useAuth()
  const { group } = useGroupScope()
  const [target, stop] = useState<Task | null>(null)
  const [search, setSearch] = useState('')
  const [stateFilter, setStateFilter] = useState('')
  const { data, error, isPending } = useAdmin<{ tasks: Task[]; partial?: boolean }>(
    'tasks' + scopedFilter(group, ns),
    true,
    5000
  )

  const tasks = useMemo(() => {
    const kw = search.trim().toLowerCase()
    const filtered = (data?.tasks ?? []).filter(
      (task) =>
        (!stateFilter || task.status === stateFilter) &&
        (!kw ||
          [
            task.id,
            task.job_id ?? '',
            task.group ?? '',
            task.namespace,
            task.identity_hash,
            task.node_id ?? '',
            task.termination_reason ?? '',
          ].some((str) => str.toLowerCase().includes(kw)))
    )
    return compact ? filtered.slice(0, 5) : filtered
  }, [compact, data?.tasks, search, stateFilter])

  const canStop = can('tasks.stop')

  const columns = useMemo<ColumnDef<Task>[]>(() => {
    const cols: ColumnDef<Task>[] = [
      {
        header: t('任务编号', 'Job ID'),
        accessorKey: 'id',
        size: 180,
        cell: ({ row }) => (
          <RecordId label="Job ID" value={row.original.job_id ?? row.original.id} />
        ),
      },
    ]
    if (cluster) {
      cols.push({
        header: t('节点', 'Worker'),
        accessorKey: 'node_id',
        size: 170,
        cell: ({ row }) =>
          row.original.node_id ? <RecordId label="Worker" value={row.original.node_id} /> : '—',
      })
    }
    if (!group) {
      cols.push({
        header: t('分组', 'Group'),
        accessorKey: 'group',
        size: 120,
        cell: ({ row }) => <code>{row.original.group || 'default'}</code>,
      })
    }
    cols.push(
      {
        header: t('命名空间', 'Namespace'),
        accessorKey: 'namespace',
        size: 135,
        cell: ({ row }) => row.original.namespace || t('默认', 'Default'),
      },
      {
        header: t('工作区', 'Workspace'),
        accessorKey: 'identity_hash',
        size: 180,
        cell: ({ row }) => <RecordId label="Workspace" value={row.original.identity_hash} />,
      },
      {
        header: t('状态 / 诊断', 'Status'),
        accessorKey: 'status',
        size: 165,
        cell: ({ row: { original: task } }) => {
          const reason =
            task.status === 'canceled' || task.status === 'timed_out'
              ? null
              : terminationLabel(task.termination_reason, t)
          return (
            <div className="flex flex-wrap items-center gap-1.5">
              <Status value={task.status} />
              {reason && (
                <span className="rounded-md bg-destructive/10 px-1.5 py-0.5 text-[0.75rem] font-medium text-destructive">
                  {reason}
                </span>
              )}
            </div>
          )
        },
      },
      {
        header: t('开始时间', 'Started'),
        accessorKey: 'started_at',
        size: 150,
        cell: ({ row }) => date(row.original.started_at),
      },
      {
        header: t('已用时间', 'Elapsed'),
        id: 'duration',
        size: 110,
        cell: ({ row: { original: v } }) =>
          duration(
            Math.max(
              0,
              (v.finished_at ? Date.parse(v.finished_at) : Date.now()) - Date.parse(v.started_at)
            )
          ),
      },
      {
        header: t('结束时间', 'Finished'),
        accessorKey: 'finished_at',
        size: 150,
        cell: ({ row }) => date(row.original.finished_at),
      }
    )
    if (canStop) {
      cols.push({
        header: t('操作', 'Actions'),
        id: 'actions',
        size: 85,
        enableHiding: false,
        cell: ({ row: { original: task } }) =>
          task.status === 'running' ? (
            <Button
              variant="link"
              size="link"
              className="text-destructive"
              onClick={() => stop(task)}
            >
              {t('停止', 'Stop')}
            </Button>
          ) : (
            '—'
          ),
      })
    }
    return cols
  }, [canStop, cluster, group, t])

  return (
    <>
      {data?.partial && <PartialNotice />}
      <DataTable<Task>
        title={compact ? t('最近任务', 'Recent jobs') : t('后台任务', 'Jobs')}
        headingLevel={compact ? 'h2' : 'h1'}
        description={
          !compact
            ? t(
                '后台任务在请求返回后继续运行，可在此查看状态或终止任务。普通命令与终端记录见“执行历史”。',
                'Background jobs continue after the request returns. See Execution history for commands and terminals.'
              )
            : undefined
        }
        rowKey="id"
        data={tasks}
        columns={columns}
        selectable={!compact}
        loading={isPending}
        error={error instanceof Error ? error.message : null}
        onRefresh={!compact ? () => void refresh('tasks') : undefined}
        exportFileName={!compact ? 'runbox_jobs' : undefined}
        emptyText={t('暂无后台任务', 'No background jobs')}
        actions={
          compact && ns === undefined ? (
            <Button variant="link" size="link" render={<a href="#tasks" />}>
              {t('查看全部', 'View all')}
            </Button>
          ) : undefined
        }
        filters={
          !compact ? (
            <div className="flex flex-wrap items-center gap-2">
              <Select
                aria-label={t('任务状态', 'Job status')}
                className="w-36 max-w-full"
                value={stateFilter}
                onValueChange={setStateFilter}
                options={[
                  { value: '', label: t('全部状态', 'All states') },
                  { value: 'running', label: t('运行中', 'Running') },
                  { value: 'succeeded', label: t('已完成', 'Succeeded') },
                  { value: 'canceled', label: t('已取消', 'Canceled') },
                  { value: 'timed_out', label: t('已超时', 'Timed out') },
                  { value: 'failed', label: t('失败', 'Failed') },
                ]}
              />
              <Input
                type="search"
                value={search}
                onChange={(e) => setSearch(e.target.value)}
                className="w-60 max-w-full pointer-fine:h-9"
                placeholder={t('搜索任务或工作区编号', 'Search job or workspace ID')}
              />
            </div>
          ) : undefined
        }
      />
      {target && (
        <Confirm
          title={t('停止任务', 'Stop job')}
          body={
            target.job_id
              ? [target.namespace || t('默认', 'Default'), target.node_id, target.job_id].join(
                  ' / '
                )
              : target.id
          }
          close={() => stop(null)}
          action={async () => {
            await request(
              'tasks/' +
                encodeURIComponent(target.id) +
                '/stop' +
                scopedFilter(target.group || group, target.namespace),
              'POST'
            )
            toast.success(t('任务已停止', 'Job stopped'))
            await refresh('tasks', 'overview', 'audit')
          }}
        />
      )}
    </>
  )
}

export function Tenants() {
  const { cluster, isSuperadmin, can } = useAuth()
  const canRead = can('files.read')
  const [directory, browse] = useState<Identity | null>(null)
  const { group } = useGroupScope()
  const { t } = useUI()
  const [selected, choose] = useState<string | undefined>()
  const [cursors, page] = useState<string[]>([])
  const names = useAdmin<{ namespaces: Namespace[]; partial?: boolean }>(
    'namespaces' + scopedFilter(group),
    !directory,
    15000
  )
  const total = names.data?.namespaces
    .filter((row) => selected === undefined || row.namespace === selected)
    .reduce((n, r) => n + r.identities, 0)
  const spaces = [...new Set(names.data?.namespaces.map((v) => v.namespace))]
  const query = new URLSearchParams({ limit: '30' })
  if (group) query.set('group', group)
  if (selected !== undefined) query.set('namespace', selected)
  if (cursors.length) query.set('after', cursors[cursors.length - 1])
  const identities = useAdmin<{ identities: Identity[]; next?: string; partial?: boolean }>(
    'identities?' + query,
    !directory,
    15000
  )
  const scope = useAdmin<Overview>(
    'overview' + scopedFilter(group, selected),
    !directory && selected !== undefined,
    6000
  )
  const list = identities.data?.identities ?? []

  const columns = useMemo<ColumnDef<Identity>[]>(() => {
    const cols: ColumnDef<Identity>[] = []
    if (!group) {
      cols.push({
        header: t('分组', 'Group'),
        accessorKey: 'group',
        size: 125,
        cell: ({ row }) => <code>{row.original.group || 'default'}</code>,
      })
    }
    cols.push(
      {
        header: t('命名空间', 'Namespace'),
        accessorKey: 'namespace',
        size: 145,
        cell: ({ row }) => row.original.namespace || t('默认', 'Default'),
      },
      {
        header: t('工作区编号', 'Workspace'),
        accessorKey: 'identity_hash',
        size: 195,
        cell: ({ row }) => <RecordId label="Workspace" value={row.original.identity_hash} />,
      }
    )
    if (cluster) {
      cols.push({
        header: t('节点', 'Worker'),
        accessorKey: 'node_id',
        size: 180,
        cell: ({ row }) =>
          row.original.node_id ? <RecordId label="Worker" value={row.original.node_id} /> : '—',
      })
    }
    cols.push(
      {
        header: t('运行中', 'Running'),
        accessorKey: 'running',
        size: 100,
        meta: { align: 'right' },
        cell: ({ row }) =>
          row.original.unavailable ? t('未上报', 'Unavailable') : row.original.running,
      },
      {
        header: t('排队中', 'Queued'),
        accessorKey: 'queued',
        size: 100,
        meta: { align: 'right' },
        cell: ({ row }) =>
          row.original.unavailable ? t('未上报', 'Unavailable') : row.original.queued,
      },
      {
        header: t('创建时间', 'Created'),
        accessorKey: 'created_at',
        size: 160,
        cell: ({ row }) => date(row.original.created_at),
      },
      {
        header: t('最近活跃', 'Last seen'),
        accessorKey: 'last_seen_at',
        size: 160,
        cell: ({ row }) => date(row.original.last_seen_at),
      },
      {
        header: t('操作', 'Actions'),
        id: 'actions',
        size: canRead ? 220 : 130,
        enableHiding: false,
        cell: ({ row }) => (
          <div className="flex items-center gap-2">
            {canRead && (
              <Button
                variant="link"
                size="link"
                disabled={row.original.unavailable}
                onClick={() => browse(row.original)}
              >
                {t('查看文件', 'Browse files')}
              </Button>
            )}
            <PolicyButton
              small
              path={'identities/' + row.original.identity_hash + '/policy'}
              label={t('工作区策略', 'Workspace policy')}
            />
          </div>
        ),
      }
    )
    return cols
  }, [cluster, group, t, canRead])
  if (directory && canRead)
    return (
      <DirectoryPage
        key={directory.identity_hash}
        workspace={directory}
        close={() => browse(null)}
      />
    )

  return (
    <div className="grid min-w-0 grid-cols-1 gap-5">
      {(names.data?.partial || identities.data?.partial || scope.data?.partial) && (
        <PartialNotice />
      )}

      <DataTable<Identity>
        title={t('工作区管理', 'Workspaces')}
        description={
          <>
            {t('每个身份对应一个独立工作区。', 'Each identity owns an isolated workspace. ')}
            {total != null &&
              t('当前范围共 ' + total + ' 个工作区。', total + ' workspaces in scope. ')}
            {canRead
              ? t('支持在线浏览和编辑 UTF-8 文件。', 'Browse and edit UTF-8 files inline.')
              : t('当前令牌无文件浏览权限。', 'This token cannot browse files.')}
          </>
        }
        rowKey="identity_hash"
        data={list}
        columns={columns}
        loading={identities.isPending || names.isPending}
        error={
          identities.error instanceof Error
            ? identities.error.message
            : scope.error instanceof Error
              ? scope.error.message
              : null
        }
        onRefresh={() => void refresh('namespaces', 'identities')}
        emptyText={t('暂无工作区', 'No workspaces')}
        actions={
          isSuperadmin ? <PolicyButton label={t('默认策略', 'Default policy')} /> : undefined
        }
        filters={
          <div className="flex flex-wrap items-center gap-2">
            <Select
              aria-label={t('命名空间', 'Namespace')}
              className="w-52 max-w-full"
              value={selected ?? '*'}
              onValueChange={(val) => {
                choose(val === '*' ? undefined : val)
                page([])
              }}
              options={[
                { value: '*', label: t('全部命名空间', 'All namespaces') },
                ...spaces.map((ns) => ({
                  value: ns,
                  label:
                    (ns || t('默认', 'Default')) +
                    ' (' +
                    names.data?.namespaces
                      .filter((n) => n.namespace === ns)
                      .reduce((sum, n) => sum + n.identities, 0) +
                    ')',
                })),
              ]}
            />
            {selected && (
              <PolicyButton
                key={selected}
                path={'namespaces/' + selected + '/policy'}
                label={t('命名空间策略', 'Namespace policy')}
              />
            )}
            {selected !== undefined && scope.data && (
              <span className="text-xs text-muted-foreground tabular-nums">
                {t('活跃工作区', 'Busy')} {scope.data.active_identities} · {t('执行中', 'Running')}{' '}
                {scope.data.running}
              </span>
            )}
          </div>
        }
        cursorPager={
          cursors.length > 0 || identities.data?.next ? (
            <div className="flex items-center justify-end gap-2">
              <Button
                variant="outline"
                disabled={!cursors.length}
                onClick={() => page(cursors.slice(0, -1))}
              >
                {t('上一页', 'Previous')}
              </Button>
              <Button
                variant="outline"
                disabled={!identities.data?.next}
                onClick={() => page([...cursors, identities.data!.next!])}
              >
                {t('下一页', 'Next')}
              </Button>
            </div>
          ) : undefined
        }
      />

      {selected !== undefined && <Tasks compact ns={selected} />}
    </div>
  )
}
