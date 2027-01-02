import { useState } from 'react'
import {
  Area,
  AreaChart,
  CartesianGrid,
  ResponsiveContainer,
  Tooltip,
  XAxis,
  YAxis,
} from 'recharts'
import {
  Timer,
  TerminalSquare,
  Folders,
  History,
  CircleAlert,
  CheckCircle2,
  Activity,
} from 'lucide-react'
import { AdminHelp } from '@/components/admin-help'
import { Button } from '@/components/ui/button'
import { Select } from '@/components/ui/select'
import { useChartPalette } from '@/theme/chart-palette'
import { usePalette } from '@/theme/palette'
import { useAdmin } from '@/api'
import type { Overview, Worker, Insights } from '@/types'
import { Pending, useUI, useAuth, useGroupScope, bytes } from '@/ui'
import { PartialNotice } from './workloads'
import {
  useInsights,
  WindowPicker,
  MachineUsage,
  Executions,
  Coverage,
  duration,
  panel,
  title,
  hint,
} from './insights'

type Sample = { time: string; running: number; queued: number }

function Trend({ data, series }: { data: Insights; series: Sample[] }) {
  const { t, dark } = useUI()
  const { palette } = usePalette()
  const chart = useChartPalette(dark)
  const [live, setLive] = useState(false)
  const start = Date.parse(data.coverage_start)
  const rows = live
    ? series
    : data.intervals.map((v, i) => {
        const end = data.intervals[i + 1]?.start ?? data.observed_at
        const time = new Date(end).toTimeString().slice(0, 5)
        return Date.parse(end) <= start && !v.completed
          ? { time }
          : { time, running: v.completed, queued: v.failed }
      })
  const labels = live
    ? [t('执行中', 'Running'), t('等待执行', 'Waiting')]
    : [t('已结束', 'Finished'), t('未成功', 'Unsuccessful')]
  const secondaryTone = live
    ? chart.secondary
    : palette.id === 'amber'
      ? 'var(--destructive)'
      : chart.warning
  const colors = [chart.primary, secondaryTone]
  const intervalNote = live
    ? t('每 3 秒采样，最多保留 100 条', 'Sampled every 3s, up to 100 points')
    : data.intervals.length === 12 &&
        Date.parse(data.intervals[1].start) - Date.parse(data.intervals[0].start) === 300000
      ? t('每 5 分钟汇总（按结束时间）', '5-minute totals by finish time')
      : t('每小时汇总（按结束时间）', 'Hourly totals by finish time')

  return (
    <section className={panel}>
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div className="flex items-center gap-1">
          <h2 className={title}>
            {live ? t('实时负载', 'Live load') : t('执行趋势', 'Execution trend')}
          </h2>
          <AdminHelp>
            <div className="grid gap-1.5">
              <div>{intervalNote}</div>
              <Coverage data={data} />
            </div>
          </AdminHelp>
        </div>
        <div className="flex flex-wrap items-center gap-3">
          <div className="flex gap-3 text-xs text-muted-foreground">
            {labels.map((v, i) => (
              <span className="inline-flex items-center gap-1.5" key={v}>
                <span className="size-2 rounded-xs" style={{ background: colors[i] }} />
                {v}
              </span>
            ))}
          </div>
          <Button variant="outline" size="sm" onClick={() => setLive(!live)}>
            {live ? <History /> : <Activity />}
            {live ? t('查看执行历史', 'Show history') : t('查看实时负载', 'Show live load')}
          </Button>
        </div>
      </div>
      <div className="relative mt-3 h-48 min-w-0">
        <ResponsiveContainer width="100%" height="100%" minWidth={0}>
          <AreaChart data={rows} margin={{ top: 8, right: 16, bottom: 0, left: 0 }}>
            <CartesianGrid vertical={false} stroke="var(--border)" />
            <XAxis
              dataKey="time"
              axisLine={{ stroke: 'var(--border)' }}
              tickLine={false}
              tickMargin={8}
              fontSize={11}
              minTickGap={25}
              tick={{ fill: 'var(--muted-foreground)' }}
            />
            <YAxis
              allowDecimals={false}
              width={28}
              axisLine={false}
              tickLine={false}
              fontSize={11}
              domain={[0, (max: number) => Math.max(2, max)]}
              tick={{ fill: 'var(--muted-foreground)' }}
            />
            <Tooltip
              contentStyle={{
                borderRadius: 8,
                background: 'var(--popover)',
                borderColor: 'var(--border)',
                color: 'var(--foreground)',
                fontSize: 12,
              }}
            />
            {labels.map((v, i) => (
              <Area
                key={v}
                name={v}
                dataKey={i ? 'queued' : 'running'}
                stroke={colors[i]}
                fill={colors[i]}
                fillOpacity={0.05}
                strokeWidth={2}
                dot={live ? false : { r: 2.5, fill: colors[i], strokeWidth: 0 }}
                isAnimationActive={false}
                type="linear"
              />
            ))}
          </AreaChart>
        </ResponsiveContainer>
        {!live &&
          data.completed > 0 &&
          data.intervals.filter((i) => i.completed > 0 || Date.parse(i.start) >= start).length ===
            1 && (
            <div className="pointer-events-none absolute inset-0 grid place-content-center text-center">
              <div className="rounded-lg border border-solid border-border bg-popover/95 px-3 py-2 text-[0.8125rem] font-medium">
                {t('目前只有一个时段的记录', 'Only one interval recorded')}
                <div className="mt-1 text-xs font-normal text-muted-foreground">
                  {t(
                    '成功 ' + (data.completed - data.failed) + ' 次，未成功 ' + data.failed + ' 次',
                    data.completed - data.failed + ' succeeded, ' + data.failed + ' unsuccessful'
                  )}
                </div>
              </div>
            </div>
          )}
        {((!live && !data.completed) || (live && !series.length)) && (
          <span className="pointer-events-none absolute inset-0 grid place-content-center text-xs text-muted-foreground">
            {live
              ? t('等待实时数据', 'Waiting for samples')
              : t('已采集时段内暂无执行记录', 'No executions in the recorded period')}
          </span>
        )}
      </div>
    </section>
  )
}

export default function Dashboard({ series }: { series: Sample[] }) {
  const { t } = useUI()
  const { cluster, can, isSuperadmin } = useAuth()
  const { group } = useGroupScope()
  const { range, setRange, query } = useInsights()
  const overview = useAdmin<Overview>(
    'overview' + (group ? '?group=' + encodeURIComponent(group) : ''),
    true,
    cluster ? 6000 : 15000
  )
  const workers = useAdmin<{ nodes: Worker[] }>(
    'nodes',
    cluster && can('nodes.read') && !group,
    15000
  )
  const d = query.data
  const o = overview.data
  const machines = d?.machines ?? []
  const [node, pickNode] = useState('')
  const machine = machines.find((m) => m.node_id === node) ?? machines[0]
  const hostOptions = machines.map((m) => {
    const n = workers.data?.nodes.find((n) => n.node_id === m.node_id)
    return {
      value: m.node_id ?? '',
      label: n?.local ? t('主节点', 'Primary') : n?.endpoint || m.node_id || t('本机', 'Local'),
    }
  })
  const up = d ? Math.max(0, Date.parse(d.observed_at) - Date.parse(d.started_at)) : 0
  const ready = workers.data?.nodes.filter(
    (n) => n.status === 'ready' && !n.volume?.allocation_blocked
  ).length
  const ownerIssue =
    d &&
    machines.some((m) =>
      m.sandboxes?.some(
        (s) => s.owner_error_at && Date.parse(d.observed_at) - Date.parse(s.owner_error_at) < 600000
      )
    )
  const warning =
    ownerIssue ||
    d?.partial ||
    o?.partial ||
    !d?.ready ||
    machines.some((m) => m.volume.allocation_blocked) ||
    ready === 0
  const metrics = d
    ? ([
        [
          t('工作区总数', 'Workspaces'),
          d.workspaces,
          t(
            '其中 ' + d.executing_workspaces + ' 个有执行记录',
            d.executing_workspaces + ' with executions'
          ),
          '#tenants',
        ],
        [
          t('执行次数', 'Executions'),
          d.completed,
          t('命令、会话、任务与终端', 'Commands, sessions, jobs & PTYs'),
          '#history',
        ],
        [
          t('执行成功率', 'Success rate'),
          d.completed
            ? (((d.completed - d.failed) * 100) / d.completed).toFixed(1) + '%'
            : t('暂无记录', 'No data'),
          t('未成功 ', 'Unsuccessful ') + d.failed + t(' 次', ''),
          '#failures',
        ],
        [
          t('平均执行耗时', 'Avg. duration'),
          d.completed ? duration(d.duration_ms / d.completed) : t('暂无记录', 'No data'),
          t('不含排队时间', 'Excludes queue time'),
          '#history',
        ],
      ] as const)
    : []

  return (
    <div className="grid min-w-0 grid-cols-1 gap-5">
      <header className="flex flex-wrap items-center justify-between gap-3">
        <div>
          <h1 className="m-0 text-xl font-semibold tracking-tight">{t('运行概览', 'Overview')}</h1>
          <div className={hint + ' mt-1 flex flex-wrap items-center gap-x-3 gap-y-1'}>
            {d && (
              <>
                <span
                  className={
                    'inline-flex items-center gap-1 ' + (warning ? 'text-warning' : 'text-success')
                  }
                >
                  {warning ? (
                    <CircleAlert className="size-3.5" />
                  ) : (
                    <CheckCircle2 className="size-3.5" />
                  )}
                  {!d.ready
                    ? t('服务未就绪', 'Service not ready')
                    : warning
                      ? t('需要检查', 'Needs attention')
                      : t('服务正常', 'Service ready')}
                </span>
                <span>Runbox {d.version}</span>
                <span>
                  {t('运行 ', 'Up ')}
                  {up >= 86400000
                    ? Math.floor(up / 86400000) +
                      t(' 天 ', ' d ') +
                      Math.floor((up / 3600000) % 24) +
                      t(' 小时', ' h')
                    : up >= 3600000
                      ? Math.floor(up / 3600000) +
                        t(' 小时 ', ' h ') +
                        Math.floor((up / 60000) % 60) +
                        t(' 分钟', ' min')
                      : up >= 60000
                        ? Math.floor(up / 60000) + t(' 分钟', ' min')
                        : Math.floor(up / 1000) + t(' 秒', ' s')}
                </span>
                <span>
                  {group
                    ? t('分组 ', 'Group ') + group
                    : cluster
                      ? t('集群', 'Cluster')
                      : t('单机', 'Standalone')}
                </span>
                {o?.node && (
                  <span className="hidden xl:inline">
                    {t('上传 ', 'Up ')}
                    {bytes(o.node.upload_bytes)} · {t('下载 ', 'Down ')}
                    {bytes(o.node.download_bytes)}
                    {o.node.rejected > 0 && ` · ${t('拒绝 ', 'Rejected ')}${o.node.rejected}`}
                  </span>
                )}
                {workers.data && (
                  <a data-admin-link="" className="text-primary" href="#nodes">
                    {t('可调度节点 ', 'Ready nodes ')}
                    {ready} / {workers.data.nodes.length}
                  </a>
                )}
              </>
            )}
          </div>
        </div>
        <WindowPicker range={range} setRange={setRange} />
      </header>

      <Pending loading={query.isPending} error={query.error || overview.error || workers.error} />
      {o?.partial && <PartialNotice />}

      {ready === 0 && (
        <a
          data-admin-link=""
          href="#nodes"
          className="rounded-xl border border-solid border-warning/20 bg-warning/10 p-3 text-sm text-warning"
        >
          {t(
            '暂无节点能接收新工作区。请检查节点审批、可用磁盘与调度状态。',
            'No nodes can accept new workspaces. Check approvals, free disk space and placement.'
          )}{' '}
          →
        </a>
      )}

      {ownerIssue && (
        <div
          role="alert"
          className="flex flex-wrap gap-2 rounded-xl border border-solid border-warning/20 bg-warning/10 p-3 text-sm text-warning"
        >
          {t(
            '最近 10 分钟有工作区因目录属主不匹配无法启动，请检查挂载目录 Linux 权限。',
            'A workspace failed to start in the last 10 minutes due to directory ownership mismatch.'
          )}
          <a data-admin-link="" className="font-semibold underline" href="#sandboxes">
            {t('查看受影响的沙箱', 'View affected sandboxes')}
          </a>
        </div>
      )}

      {d && (
        <>
          <dl className="m-0 grid grid-cols-2 gap-y-5 border-0 border-b border-solid border-border pb-5 @4xl/content:grid-cols-4">
            {metrics.map(([label, value, note, href], index) => {
              const Icon = [Folders, TerminalSquare, CheckCircle2, Timer][index]
              return (
                <div
                  key={label}
                  className="min-w-0 border-0 border-solid border-border px-3 odd:pl-0 even:border-l @4xl/content:not-first:border-l @4xl/content:not-first:pl-5"
                >
                  <a data-admin-link="" href={href} className="group block rounded-md">
                    <dt className="flex items-center gap-2 text-[0.8125rem] font-medium text-muted-foreground transition-colors group-hover:text-primary">
                      <span className="hidden @md/content:inline-flex">
                        <Icon className="size-4" />
                      </span>
                      <span>{label}</span>
                    </dt>
                    <dd className="m-0 mt-1.5 text-xl font-semibold tracking-tight text-foreground tabular-nums [overflow-wrap:anywhere] @xl/content:text-[1.75rem]">
                      {value}
                    </dd>
                    <div
                      className={
                        'mt-1 text-xs ' +
                        (href === '#failures' && d.failed
                          ? 'text-destructive'
                          : 'text-muted-foreground')
                      }
                    >
                      {note}
                    </div>
                  </a>
                </div>
              )
            })}
          </dl>

          <div
            className={
              'grid min-w-0 grid-cols-1 gap-4 ' +
              (machines.length ? '@4xl/content:grid-cols-[1.65fr_1fr]' : '')
            }
          >
            <Trend data={d} series={series} />
            {machines.length > 0 && (
              <section className={panel}>
                <div className="mb-3.5 flex items-center justify-between gap-2">
                  <div className="flex items-center gap-1">
                    <h2 className={title}>{t('主机资源', 'Host resources')}</h2>
                    <AdminHelp>
                      {t(
                        '按整机统计，包含宿主机上其他程序的占用。',
                        'Machine totals include other programs on the host.'
                      )}
                    </AdminHelp>
                  </div>
                  <a data-admin-link="" href="#sandboxes" className="text-xs text-primary">
                    {t('查看沙箱', 'View sandboxes')} →
                  </a>
                </div>
                {machine.node_id && (
                  <div className="mb-3.5">
                    <Select
                      aria-label={t('查看节点资源', 'Node resources')}
                      className="w-full max-w-full"
                      options={hostOptions}
                      value={machine.node_id}
                      onValueChange={pickNode}
                    />
                  </div>
                )}
                <MachineUsage machine={machine} />
              </section>
            )}
          </div>

          <div
            className={
              'grid min-w-0 grid-cols-1 gap-4 ' +
              (isSuperadmin && !group && machines.some((m) => m.pool)
                ? '@4xl/content:grid-cols-2'
                : '')
            }
          >
            <section className={panel + ' flex flex-wrap items-center gap-x-6 gap-y-2.5'}>
              <h2 className={title + ' flex items-center gap-2'}>
                <Activity className="size-4 text-primary" />
                {t('当前负载', 'Current load')}
              </h2>
              {[
                [t('处理中', 'Running'), o?.running],
                [t('排队中', 'Waiting'), o?.queued],
                [t('活跃工作区', 'Busy workspaces'), o?.active_identities],
                [t('后台任务', 'Jobs'), o?.running_jobs],
              ].map(([name, n]) => (
                <div key={name} className={hint}>
                  {name}{' '}
                  <b className="ml-1 text-sm font-semibold text-foreground tabular-nums">
                    {n ?? '—'}
                  </b>
                </div>
              ))}
              <a data-admin-link="" href="#tasks" className="ml-auto text-xs text-primary">
                {t('查看任务', 'View tasks')} →
              </a>
            </section>

            {isSuperadmin && !group && machines.some((m) => m.pool) && (
              <a
                data-admin-link=""
                href="#sandboxes"
                className={
                  panel +
                  ' flex flex-wrap items-center gap-x-6 gap-y-2.5 text-[0.8125rem] transition-colors hover:bg-(--row-hover)'
                }
              >
                <strong className={title}>{t('沙箱容器', 'Sandboxes')}</strong>
                {(
                  [
                    ['shared_ready', t('共享', 'Shared')],
                    ['dedicated_active', t('独享', 'Dedicated')],
                    ['ephemeral_active', t('一次性', 'One-shot')],
                    ['warm_standby', t('待命', 'Standby')],
                  ] as const
                ).map(([key, label]) => (
                  <span key={key} className="text-muted-foreground">
                    {label}{' '}
                    <b className="ml-1 text-sm font-semibold text-foreground tabular-nums">
                      {machines.reduce((n, m) => n + (m.pool?.[key] ?? 0), 0)}
                    </b>
                  </span>
                ))}
                <span className="ml-auto text-xs text-primary">{t('容器详情', 'Details')} →</span>
              </a>
            )}
          </div>

          <Executions data={d} compact />
        </>
      )}
    </div>
  )
}
