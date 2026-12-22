import { PolicyButton } from './policy'
import { useState } from 'react'
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from './components/ui/table'
import { Button } from './components/ui/button'
import { useAdmin, request, refresh } from './api'
import type { Task, Identity, Namespace, Overview } from './types'
import { useUI, useAuth, Confirm, ID, Empty, Pending, Title, Status, date, bytes } from './ui'

function filter(ns?: string) {
  return ns === undefined ? '' : '?namespace=' + encodeURIComponent(ns)
}

export function PartialNotice() {
  const { t } = useUI()
  return (
    <p role="status" className="px-4 py-3 text-sm text-amber-700 dark:text-amber-300">
      {t(
        '部分 Worker 暂未响应，实时统计和任务列表可能不完整。',
        'Some Workers did not respond. Live counters and job lists may be incomplete.'
      )}
    </p>
  )
}

export function Tasks({ compact = false, ns }: { compact?: boolean; ns?: string }) {
  const { t } = useUI()
  const { can, cluster } = useAuth()
  const [target, stop] = useState<Task | null>(null)
  const [search, change] = useState('')
  const { data, error, isPending } = useAdmin<{ tasks: Task[]; partial?: boolean }>(
    'tasks' + filter(ns),
    true,
    5000
  )
  const tasks = (data?.tasks ?? []).filter((task) =>
    [task.id, task.namespace, task.identity_hash, task.status, task.node_id ?? ''].some((str) =>
      str.includes(search.trim())
    )
  )
  const cols = [
    t('任务 ID', 'Job ID'),
    ...(cluster ? [t('节点', 'Worker')] : []),
    t('命名空间', 'Namespace'),
    t('身份哈希', 'Identity hash'),
    t('状态', 'Status'),
    t('开始时间', 'Started'),
    t('结束时间', 'Finished'),
  ]
  if (can('tasks.stop')) cols.push(t('操作', 'Actions'))
  return (
    <>
      {!compact && (
        <Title
          title={t('后台任务', 'Jobs')}
          description={t(
            '按任务 ID、身份哈希或命名空间筛选。',
            'Filter by job ID, identity hash or namespace.'
          )}
        >
          <input
            type="search"
            value={search}
            onChange={(e) => change(e.target.value)}
            placeholder={t('搜索任务', 'Search jobs')}
          />
        </Title>
      )}
      <section className="panel">
        {compact && (
          <h2>
            {t('最近任务', 'Recent jobs')}
            {ns === undefined && (
              <a className="link" href="#tasks">
                {t('查看全部', 'View all')}
              </a>
            )}
          </h2>
        )}
        <Pending loading={isPending} error={error} />
        {data?.partial && <PartialNotice />}
        {data &&
          (tasks.length ? (
            <Table>
              <TableHeader>
                <TableRow>
                  {cols.map((x) => (
                    <TableHead key={x}>{x}</TableHead>
                  ))}
                </TableRow>
              </TableHeader>
              <TableBody>
                {(compact ? tasks.slice(0, 5) : tasks).map((task) => (
                  <TableRow key={task.id}>
                    <TableCell>
                      <ID value={task.job_id ?? task.id} />
                    </TableCell>
                    {cluster && (
                      <TableCell>{task.node_id && <ID value={task.node_id} />}</TableCell>
                    )}
                    <TableCell>{task.namespace || t('未分组', 'Unscoped')}</TableCell>
                    <TableCell>
                      <ID value={task.identity_hash} />
                    </TableCell>
                    <TableCell>
                      <Status value={task.status} />
                      {task.policy_changed && (
                        <p className="warning">{t('沿用启动时策略', 'Using earlier limits')}</p>
                      )}
                    </TableCell>
                    <TableCell>{date(task.started_at)}</TableCell>
                    <TableCell>{date(task.finished_at)}</TableCell>
                    {can('tasks.stop') && (
                      <TableCell>
                        {task.status === 'running' && (
                          <button className="link text-danger" onClick={() => stop(task)}>
                            {t('停止', 'Stop')}
                          </button>
                        )}
                      </TableCell>
                    )}
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          ) : (
            <Empty>{t('没有符合条件的后台任务。', 'No jobs match this view.')}</Empty>
          ))}
      </section>
      {target && (
        <Confirm
          title={t('停止任务', 'Stop job')}
          body={
            target.job_id
              ? [target.namespace || t('未分组', 'Unscoped'), target.node_id, target.job_id].join(
                  ' / '
                )
              : target.id
          }
          close={() => stop(null)}
          action={async () => {
            await request(
              'tasks/' + encodeURIComponent(target.id) + '/stop' + filter(target.namespace),
              'POST'
            )
            await refresh('tasks', 'overview', 'audit')
          }}
        />
      )}
    </>
  )
}

export function Tenants() {
  const { cluster, session } = useAuth()
  const { t } = useUI()
  const [selected, choose] = useState<string | undefined>()
  const [cursors, page] = useState<string[]>([])
  const names = useAdmin<{ namespaces: Namespace[]; partial?: boolean }>('namespaces', true, 15000)
  const usage = names.data?.namespaces.find((row) => row.namespace === selected)?.usage
  const query = new URLSearchParams({ limit: '30' })
  if (selected !== undefined) query.set('namespace', selected)
  if (cursors.length) query.set('after', cursors[cursors.length - 1])
  const identities = useAdmin<{ identities: Identity[]; next?: string; partial?: boolean }>(
    'identities?' + query,
    true,
    15000
  )
  const scope = useAdmin<Overview>('overview' + filter(selected), selected !== undefined, 6000)
  return (
    <>
      <Title
        title={t('租户与身份', 'Workspaces')}
        description={t('按命名空间查看独立的工作区。', 'Inspect isolated workspaces by namespace.')}
      >
        {!session.namespaces?.length && <PolicyButton label={t('默认策略', 'Default policy')} />}
      </Title>
      <Pending error={names.error} loading={names.isPending} />
      {(names.data?.partial || identities.data?.partial || scope.data?.partial) && (
        <PartialNotice />
      )}
      <div className="toolbar">
        <select
          aria-label={t('命名空间', 'Namespace')}
          value={selected ?? '*'}
          onChange={(e) => {
            choose(e.target.value === '*' ? undefined : e.target.value)
            page([])
          }}
        >
          <option value="*">{t('全部命名空间', 'All namespaces')}</option>
          {names.data?.namespaces.map((n) => (
            <option key={n.namespace} value={n.namespace}>
              {n.namespace || t('未分组', 'Unscoped')} ({n.identities})
            </option>
          ))}
        </select>
        {selected && (
          <PolicyButton
            key={selected}
            path={'namespaces/' + selected + '/policy'}
            label={t('命名空间策略', 'Namespace policy')}
          />
        )}
        {selected !== undefined && scope.data && (
          <span>
            {t('活跃身份', 'Active identities')} {scope.data.active_identities}　
            {t('运行中', 'Running')} {scope.data.running}
          </span>
        )}
      </div>
      {usage && usage.active > 0 && (
        <section className="panel">
          <h2>
            {t('活跃身份的资源用量', 'Active identity usage')}{' '}
            <small>
              {t('采样', 'Sampled')} {usage.sampled} / {usage.active}
            </small>
          </h2>
          <div className="flex flex-wrap gap-5 px-4 py-3 text-sm">
            <span>
              {t('内存', 'Memory')} {bytes(usage.memory_bytes)}
            </span>
            <span>
              {t('进程', 'Processes')} {usage.pids ?? '—'}
            </span>
            <span>
              {t('累计 CPU 时间', 'CPU time')}{' '}
              {usage.cpu_usage_us == null ? '—' : (usage.cpu_usage_us / 1000000).toFixed(2) + ' s'}
            </span>
            <span>
              {t('入站 / 出站', 'Ingress / egress')} {bytes(usage.ingress_bytes)} /{' '}
              {bytes(usage.egress_bytes)} ({usage.network_sampled} / {usage.active})
            </span>
          </div>
        </section>
      )}
      <section className="panel">
        <Pending loading={identities.isPending} error={identities.error || scope.error} />
        {identities.data &&
          (!identities.data.identities.length ? (
            <Empty>{t('该范围内还没有工作区。', 'No workspaces in this scope.')}</Empty>
          ) : (
            <Table>
              <TableHeader>
                <TableRow>
                  {[
                    t('命名空间', 'Namespace'),
                    t('身份哈希', 'Identity hash'),
                    ...(cluster ? [t('节点', 'Worker')] : []),
                    t('运行', 'Running'),
                    t('等待', 'Queued'),
                    t('创建时间', 'Created'),
                    t('最近活动', 'Last seen'),
                    t('资源策略', 'Policy'),
                  ].map((x) => (
                    <TableHead key={x}>{x}</TableHead>
                  ))}
                </TableRow>
              </TableHeader>
              <TableBody>
                {identities.data.identities.map((item) => (
                  <TableRow key={item.identity_hash}>
                    <TableCell>{item.namespace || t('未分组', 'Unscoped')}</TableCell>
                    <TableCell>
                      <ID value={item.identity_hash} />
                    </TableCell>
                    {cluster && (
                      <TableCell>{item.node_id && <ID value={item.node_id} />}</TableCell>
                    )}
                    <TableCell>{item.unavailable ? '—' : item.running}</TableCell>
                    <TableCell>{item.unavailable ? '—' : item.queued}</TableCell>
                    <TableCell>{date(item.created_at)}</TableCell>
                    <TableCell>{date(item.last_seen_at)}</TableCell>
                    <TableCell>
                      <PolicyButton
                        small
                        path={'identities/' + item.identity_hash + '/policy'}
                        label={t('身份策略', 'Identity policy')}
                      />
                    </TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          ))}
        {(!!cursors.length || identities.data?.next) && (
          <div className="actions p-3">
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
        )}
      </section>
      {selected !== undefined && (
        <div className="mt-5">
          <Tasks compact ns={selected} />
        </div>
      )}
    </>
  )
}
