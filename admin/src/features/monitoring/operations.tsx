import { useState } from 'react'
import { AdminHelp } from '@/components/admin-help'
import { Button } from '@/components/ui/button'
import { Tabs, TabsList, TabsTrigger, TabsContent } from '@/components/ui/tabs'
import { Pending, bytes, date, short, useUI, useGroupScope } from '@/ui'
import { Tasks } from './workloads'
import { WindowPicker, useInsights, panel, hint, title, Executions, MachineUsage } from './insights'

function History() {
  const { query, range, setRange } = useInsights()
  const { t } = useUI()
  return (
    <div className="grid min-w-0 grid-cols-1 gap-4">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <span className={hint}>
          {t(
            '最多展示最近 50 条记录，未成功包含报错、取消与超时。',
            'Up to 50 recent executions. Unsuccessful includes errors, cancellations and timeouts.'
          )}
        </span>
        <WindowPicker range={range} setRange={setRange} />
      </div>
      <Pending loading={query.isPending} error={query.error} />
      {query.data && <Executions data={query.data} />}
    </div>
  )
}

export function TaskPage() {
  const { t } = useUI()
  const [tab, setTab] = useState(
    location.hash === '#tasks' || location.hash === '#workloads' ? 'jobs' : 'history'
  )
  return (
    <Tabs value={tab} onValueChange={setTab} className="grid min-w-0 grid-cols-1 gap-4">
      <TabsList aria-label={t('任务管理', 'Tasks')}>
        <TabsTrigger value="jobs">{t('后台任务', 'Background Jobs')}</TabsTrigger>
        <TabsTrigger value="history">{t('执行历史', 'Execution history')}</TabsTrigger>
      </TabsList>
      <TabsContent value="jobs">
        <Tasks />
      </TabsContent>
      <TabsContent value="history">
        <History />
      </TabsContent>
    </Tabs>
  )
}

export function Sandboxes() {
  const { group, setGroup } = useGroupScope()
  const { t } = useUI()
  const { query } = useInsights()
  const kinds: Record<string, string> = {
    shared: t('共享', 'Shared'),
    dedicated: t('独享', 'Dedicated'),
    ephemeral: t('一次性', 'One-shot'),
  }
  const data = query.data
  return (
    <div className="grid min-w-0 grid-cols-1 gap-5">
      <header className="flex items-center gap-1">
        <h1 className="m-0 text-xl font-semibold tracking-tight">{t('沙箱管理', 'Sandboxes')}</h1>
        <AdminHelp>
          {t(
            '查看容器池镜像、运行时与各沙箱容器的资源读数。CPU 为两次采样间的平均核数。',
            'Inspect container pool images, runtimes and live container resource counters.'
          )}
        </AdminHelp>
      </header>
      {group ? (
        <section className={panel}>
          {t('容器可能由多个分组共用。', 'Containers can be shared across groups. ')}
          <Button variant="link" size="link" onClick={() => setGroup(undefined)}>
            {t('切换至全部分组查看主机资源', 'Show all groups to see host resources')}
          </Button>
        </section>
      ) : (
        <>
          <Pending loading={query.isPending} error={query.error} />
          {data?.partial && (
            <div className="rounded-xl border border-solid border-warning/20 bg-warning/10 p-3 text-sm text-warning">
              {t(
                '部分节点或容器暂未上报，当前列表可能不完整。',
                'Some nodes or containers did not report. This list may be incomplete.'
              )}
            </div>
          )}
          {data && !data.machines?.length && (
            <div className={panel}>
              {t(
                '尚未收到节点数据。请检查集群节点的连接状态。',
                'No machines reported. Check node connectivity.'
              )}
            </div>
          )}
          {data?.machines?.map(({ pool: p, ...m }, index) => (
            <section key={index} className={panel + ' grid gap-4'}>
              <div className="flex flex-wrap items-center justify-between gap-2">
                <h2 className={title}>{m.node_id || t('本机', 'Local machine')}</h2>
                {p && (
                  <div className={hint}>
                    Docker{' '}
                    {p.docker_available ? t('可用', 'available') : t('不可用', 'unavailable')} ·
                    gVisor{' '}
                    {p.gvisor_available ? t('可用', 'available') : t('未检测到', 'not detected')}
                  </div>
                )}
              </div>
              {!p ? (
                <div className={hint}>
                  {t(
                    '此节点未启用 Docker 容器池，命令由节点执行器直接运行。',
                    'Docker pooling is off. The node executor runs commands directly.'
                  )}
                </div>
              ) : (
                <>
                  <div className={hint + ' break-all'}>
                    {t('默认镜像 ', 'Default image ')}
                    <code className="rounded-md bg-muted px-1.5 py-0.5 text-xs text-foreground">
                      {p.image}
                    </code>{' '}
                    ·{' '}
                    {p.image_ready
                      ? t('已就绪', 'Ready')
                      : p.image_pulling
                        ? t('正在拉取', 'Pulling')
                        : t('未就绪', 'Not ready')}
                  </div>
                  <dl className="m-0 grid grid-cols-2 gap-y-4 border-0 border-y border-solid border-border py-3.5 @4xl/content:grid-cols-4">
                    {[
                      [kinds.shared, p.shared_ready, t('多工作区复用', 'Reused across workspaces')],
                      [
                        kinds.dedicated,
                        p.dedicated_active,
                        t('单工作区独享', 'Reserved per workspace'),
                      ],
                      [kinds.ephemeral, p.ephemeral_active, t('单次用完销毁', 'Destroyed on exit')],
                      [
                        t('待命预热', 'Standby'),
                        p.warm_standby,
                        t('目标 ' + p.warm_target + ' 个', 'Target ' + p.warm_target),
                      ],
                    ].map(([label, count, note]) => (
                      <div
                        key={label}
                        className="min-w-0 border-0 border-solid border-border px-3 odd:pl-0 even:border-l @4xl/content:not-first:border-l @4xl/content:not-first:pl-4"
                      >
                        <dt className="text-xs font-medium text-muted-foreground">{label}</dt>
                        <dd className="m-0 mt-1 text-xl font-semibold tabular-nums">{count}</dd>
                        <div className="mt-0.5 text-xs text-muted-foreground">{note}</div>
                      </div>
                    ))}
                  </dl>
                  {m.sandboxes?.length ? (
                    <div className="min-w-0 overflow-x-auto border-0 border-b border-solid border-border">
                      <table className="w-full border-collapse text-left text-[0.8125rem] whitespace-nowrap">
                        <thead className="bg-(--table-heading) text-muted-foreground">
                          <tr>
                            {[
                              t('容器 / 镜像', 'Container / image'),
                              t('形态', 'Tier'),
                              t('当前负载', 'Load'),
                              t('CPU 用量', 'CPU'),
                              t('内存 / 上限', 'Memory / limit'),
                              t('进程数', 'PIDs'),
                              t('最近使用', 'Last used'),
                            ].map((v) => (
                              <th
                                key={v}
                                className="h-10 px-3 font-medium first:rounded-l-md last:rounded-r-md"
                              >
                                {v}
                              </th>
                            ))}
                          </tr>
                        </thead>
                        <tbody>
                          {m.sandboxes.map((s) => {
                            const u = s.usage,
                              missing = t('未采集', 'No sample')
                            return (
                              <tr
                                key={s.id}
                                className="border-0 border-b border-solid border-border/80 transition-colors last:border-0 hover:bg-(--row-hover) [&>td]:px-3 [&>td]:py-2.5"
                              >
                                <td>
                                  {s.owner_error_at && (
                                    <div className="text-xs text-destructive">
                                      {t('目录属主校验失败 ', 'Directory owner mismatch ')}
                                      {date(s.owner_error_at)}
                                    </div>
                                  )}
                                  <code title={s.id} className="text-xs">
                                    {short(s.id)}
                                  </code>
                                  <div className="text-xs text-muted-foreground">
                                    {s.image} · {s.runtime || t('默认', 'Default')}
                                  </div>
                                </td>
                                <td>
                                  {s.standby
                                    ? t('预热待用', 'Standby')
                                    : (kinds[s.isolation] ?? s.isolation)}
                                </td>
                                <td>
                                  {s.unavailable
                                    ? t('未上报', 'Unavailable')
                                    : s.running || s.queued
                                      ? t(
                                          s.running + ' 执行中，' + s.queued + ' 等待',
                                          s.running + ' running, ' + s.queued + ' waiting'
                                        )
                                      : t('空闲', 'Idle')}
                                </td>
                                <td className="tabular-nums">
                                  {s.cpu_cores_used == null
                                    ? missing
                                    : s.cpu_cores_used.toFixed(2) + t(' 核', ' cores')}
                                </td>
                                <td className="tabular-nums">
                                  {u?.memory_bytes == null
                                    ? missing
                                    : bytes(u.memory_bytes) +
                                      (u.memory_limit ? ' / ' + bytes(u.memory_limit) : '')}
                                </td>
                                <td className="tabular-nums">{u?.pids ?? missing}</td>
                                <td className="tabular-nums">
                                  {s.standby ? t('等待分配', 'Standby') : date(s.last_used)}
                                </td>
                              </tr>
                            )
                          })}
                        </tbody>
                      </table>
                    </div>
                  ) : (
                    <div className={hint}>
                      {t(
                        '当前暂无运行中的沙箱容器，按需容器将在收到请求后创建。',
                        'No active containers. On-demand sandboxes appear when requests arrive.'
                      )}
                    </div>
                  )}
                </>
              )}
              <details className="text-sm">
                <summary className="cursor-pointer text-[0.8125rem] font-medium text-primary">
                  {t('查看主机资源', 'Host resources')}
                </summary>
                <div className="pt-3">
                  <MachineUsage machine={m} />
                </div>
              </details>
            </section>
          ))}
        </>
      )}
    </div>
  )
}
