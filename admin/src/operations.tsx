import { Button } from './components/ui/button'
import { useState } from 'react'
import { Tasks } from './workloads'
import { Tabs, TabsList, TabsTrigger, TabsContent } from './components/ui/tabs'
import { Pending, bytes, date, short, useUI, useGroupScope } from './ui'
import {
  WindowPicker,
  useInsights,
  panel,
  hint,
  title,
  Executions,
  Coverage,
  MachineUsage,
} from './insights'

function History() {
  const { query, range, setRange } = useInsights()
  const { t } = useUI()
  return (
    <div className="grid min-w-0 grid-cols-1 gap-4">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <span className={hint}>
          {t(
            '每个列表最多显示最近 50 条。未成功包括出错、取消和超时。',
            'Up to 50 results per list. Unsuccessful includes errors, cancellations and timeouts.'
          )}
        </span>
        <WindowPicker range={range} setRange={setRange} />
      </div>
      <Pending loading={query.isPending} error={query.error} />
      {query.data && (
        <>
          <Coverage data={query.data} />
          <Executions data={query.data} />
        </>
      )}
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
        <div className={hint + ' mb-3'}>
          {t(
            '后台任务可以在调用结束后继续运行。这里可以查看进度或停止任务。普通命令和终端记录在执行历史中。',
            'Jobs continue after the request returns. Track or stop them here. See execution history for commands and terminal sessions.'
          )}
        </div>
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
    <>
      <header>
        <h1 className="m-0 text-2xl font-semibold tracking-tight">{t('沙箱管理', 'Sandboxes')}</h1>
        <div className={hint + ' mt-1'}>
          {t(
            '查看运行环境、镜像和每个容器当前占用的资源。',
            'Inspect environments, images and current per-container usage.'
          )}
        </div>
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
            <div className="text-sm text-warning">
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
            <section key={index} className={panel + ' grid gap-5'}>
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
                    '此节点没有启用 Docker 容器池，命令由节点上的执行器直接运行。',
                    'Docker pooling is off. The node executor runs commands directly.'
                  )}
                </div>
              ) : (
                <>
                  <div className={hint + ' break-all'}>
                    {t('默认镜像 ', 'Default image ')}
                    <code>{p.image}</code> ·{' '}
                    {p.image_ready
                      ? t('可使用', 'Ready')
                      : p.image_pulling
                        ? t('正在下载', 'Downloading')
                        : t('未就绪', 'Not ready')}
                  </div>
                  <div className="grid grid-cols-2 gap-3 @4xl/content:grid-cols-4">
                    {[
                      [
                        kinds.shared,
                        p.shared_ready,
                        t('多个工作区复用', 'Reused across workspaces'),
                      ],
                      [
                        kinds.dedicated,
                        p.dedicated_active,
                        t(
                          '分配给单个工作区，包含空闲容器',
                          'Reserved for one workspace, including idle containers'
                        ),
                      ],
                      [
                        kinds.ephemeral,
                        p.ephemeral_active,
                        t('当前在用，结束后销毁', 'In use until the request ends'),
                      ],
                      [
                        t('已预热', 'Standby'),
                        p.warm_standby,
                        t(
                          '目标 ' + p.warm_target + ' 个，供一次性请求使用',
                          'Target ' + p.warm_target + ' for one-shot requests'
                        ),
                      ],
                    ].map(([label, count, note]) => (
                      <div className="rounded-lg bg-muted/65 p-3" key={label}>
                        <div className="flex items-baseline justify-between gap-2 text-sm">
                          {label}
                          <b className="text-lg tabular-nums">{count}</b>
                        </div>
                        <div className={hint}>{note}</div>
                      </div>
                    ))}
                  </div>
                  {m.sandboxes?.length ? (
                    <div className="min-w-0 overflow-auto">
                      <table className="w-full border-collapse text-left text-[0.8125rem] whitespace-nowrap">
                        <thead>
                          <tr>
                            {[
                              t('容器 / 镜像', 'Container / image'),
                              t('用途', 'Type'),
                              t('当前负载', 'Current load'),
                              t('CPU 用量', 'CPU used'),
                              t('内存 / 上限', 'Memory / limit'),
                              t('进程数', 'Processes'),
                              t('最近使用', 'Last used'),
                            ].map((v) => (
                              <th key={v} className="pb-3 pr-5 font-medium text-muted-foreground">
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
                                className="border-0 border-t border-solid border-border/70 [&>td]:py-3 [&>td]:pr-5"
                              >
                                <td>
                                  {s.owner_error_at && (
                                    <div className="text-xs text-destructive">
                                      {t('上次目录属主校验失败 ', 'Last directory owner mismatch ')}
                                      {date(s.owner_error_at)}
                                    </div>
                                  )}
                                  <code title={s.id}>{short(s.id)}</code>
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
                                <td>
                                  {s.cpu_cores_used == null
                                    ? missing
                                    : s.cpu_cores_used.toFixed(2) + t(' 核', ' cores')}
                                </td>
                                <td>
                                  {u?.memory_bytes == null
                                    ? missing
                                    : bytes(u.memory_bytes) +
                                      (u.memory_limit ? ' / ' + bytes(u.memory_limit) : '')}
                                </td>
                                <td>{u?.pids ?? missing}</td>
                                <td>{s.standby ? t('等待分配', 'Standby') : date(s.last_used)}</td>
                              </tr>
                            )
                          })}
                        </tbody>
                      </table>
                      <p className={hint}>
                        {t(
                          'CPU 按两次采样之间的平均使用核数计算。首次采样或容器未提供读数时，显示“未采集”。',
                          'CPU is the average number of cores used between samples. Missing counters and first CPU readings show no sample.'
                        )}
                      </p>
                    </div>
                  ) : (
                    <div className={hint}>
                      {t(
                        '当前没有可列出的容器。按需创建的沙箱会在收到请求后出现。',
                        'No containers to show. On-demand sandboxes appear when requests arrive.'
                      )}
                    </div>
                  )}
                </>
              )}
              <details className="text-sm">
                <summary className="mb-3 cursor-pointer text-primary">
                  {t('查看主机资源', 'Host resources')}
                </summary>
                <MachineUsage machine={m} />
              </details>
            </section>
          ))}
        </>
      )}
    </>
  )
}
