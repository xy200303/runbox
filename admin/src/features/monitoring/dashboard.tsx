import { Button } from '@/components/ui/button'
import { useState } from 'react'
import { Select } from '@/components/ui/select'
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
  const colors = [dark ? '#9baeff' : '#4054dc', dark ? '#ffad75' : '#cf6024']
  return (
    <section className={panel}>
      <div className="flex flex-wrap items-center justify-between gap-3">
        <h2 className={title}>
          {live ? t('实时负载', 'Live load') : t('执行趋势', 'Execution trend')}
        </h2>
        <Button variant="outline" size="sm" onClick={() => setLive(!live)}>
          {live ? <History /> : <Activity />}
          {live ? t('查看执行历史', 'Show history') : t('查看实时负载', 'Show live load')}
        </Button>
      </div>
      <div className="my-3 flex flex-wrap items-center justify-between gap-2 text-xs text-muted-foreground">
        <span>
          {live
            ? t(
                '打开页面后每 3 秒采样，最多显示 100 次',
                'Every 3 seconds since opening, up to 100 samples'
              )
            : data.intervals.length === 12 &&
                Date.parse(data.intervals[1].start) - Date.parse(data.intervals[0].start) === 300000
              ? t('每 5 分钟汇总，横轴为时段结束时间', '5-minute totals by end time')
              : t('每小时汇总，横轴为时段结束时间', 'Hourly totals by end time')}
        </span>
        <div className="flex gap-3">
          {labels.map((v, i) => (
            <span className="inline-flex items-center gap-1.5" key={v}>
              <span className="size-2 rounded-full" style={{ background: colors[i] }} />
              {v}
            </span>
          ))}
        </div>
      </div>
      <div className="relative h-44 min-w-0">
        <ResponsiveContainer width="100%" height="100%" minWidth={0}>
          <AreaChart data={rows} margin={{ top: 8, right: 17, bottom: 0, left: 0 }}>
            <CartesianGrid vertical={false} stroke="var(--border)" strokeDasharray="3 4" />
            <XAxis
              dataKey="time"
              axisLine={false}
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
                borderRadius: 10,
                background: 'var(--card)',
                borderColor: 'var(--border)',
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
                fillOpacity={0.07}
                strokeWidth={2}
                dot={live ? false : { r: 2.6, fill: colors[i], strokeWidth: 0 }}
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
              <div className="rounded-lg bg-card/95 px-3 py-2 text-[0.8125rem] font-medium">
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
          t('含命令、会话、后台任务和终端', 'Commands, sessions, jobs and terminals'),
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
          t('从启动到结束，不含排队', 'Excludes queue time'),
          '#history',
        ],
      ] as const)
    : []
  return (
    <>
      <header className="flex flex-wrap items-center justify-between gap-3">
        <div>
          <h1 className="m-0 text-2xl font-semibold tracking-tight">{t('运行概览', 'Overview')}</h1>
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
                  {t('已运行 ', 'Uptime ')}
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
                {workers.data && (
                  <a data-admin-link="" className="text-primary" href="#nodes">
                    {t('可接收新工作区的节点 ', 'Nodes accepting work ')}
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
          className="rounded-lg bg-warning/10 p-3 text-sm text-warning"
        >
          {t(
            '暂无节点能接收新工作区。检查节点是否已批准、有足够的可用磁盘并开启了调度。',
            'No nodes can accept new workspaces. Check approvals, free disk space and placement settings.'
          )}{' '}
          →
        </a>
      )}
      {ownerIssue && (
        <div
          role="alert"
          className="flex flex-wrap gap-2 rounded-lg bg-warning/10 p-3 text-sm text-warning"
        >
          {t(
            '最近 10 分钟有工作区因目录属主不匹配而无法启动。请检查挂载目录是否支持 Linux 用户权限。',
            'A workspace failed to start in the last 10 minutes because its owner did not match. Check Linux ownership on the mounted storage.'
          )}
          <a data-admin-link="" className="font-semibold underline" href="#sandboxes">
            {t('查看受影响的沙箱', 'View affected sandboxes')}
          </a>
        </div>
      )}
      {d && (
        <>
          <div className="grid grid-cols-2 gap-3.5 @4xl/content:grid-cols-4">
            {metrics.map(([label, value, note, href], index) => {
              const Icon = [Folders, TerminalSquare, CheckCircle2, Timer][index]
              return (
                <a
                  data-admin-link=""
                  key={label}
                  href={href}
                  className={
                    panel +
                    ' group flex flex-col justify-between gap-2 transition-colors hover:border-primary/40'
                  }
                >
                  <span className="flex items-center justify-between gap-1 text-[0.8125rem] font-medium text-muted-foreground">
                    {label}
                    <span className="grid size-8.5 shrink-0 place-items-center rounded-xl bg-accent/85 text-primary transition-colors group-hover:bg-accent">
                      <Icon className="size-4" />
                    </span>
                  </span>
                  <strong className="text-2xl font-semibold tracking-tight tabular-nums">
                    {value}
                  </strong>
                  <span
                    className={
                      'text-xs ' +
                      (href === '#failures' && d.failed
                        ? 'text-destructive'
                        : 'text-muted-foreground')
                    }
                  >
                    {note}
                  </span>
                </a>
              )
            })}
          </div>
          <Coverage data={d} />
          <div
            className={
              'grid min-w-0 grid-cols-1 gap-4 ' +
              (machines.length ? '@4xl/content:grid-cols-[1.6fr_1fr]' : '')
            }
          >
            <Trend data={d} series={series} />
            {machines.length > 0 && (
              <section className={panel}>
                <div className="mb-4 flex items-center justify-between">
                  <h2 className={title}>{t('主机资源', 'Host resources')}</h2>
                  <a data-admin-link="" href="#sandboxes" className="text-xs text-primary">
                    {t('查看沙箱', 'View sandboxes')} →
                  </a>
                </div>
                {machine.node_id && (
                  <div className="mb-4">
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
                <div className={hint + ' mt-4'}>
                  {t('按主机统计，包含其他程序占用。', 'Machine totals include other programs.')}
                </div>
              </section>
            )}
          </div>
          <section className={panel + ' flex flex-wrap items-center gap-x-8 gap-y-3'}>
            <h2 className={title + ' flex items-center gap-2'}>
              <Activity className="size-4 text-primary" />
              {t('当前负载', 'Current load')}
            </h2>
            {[
              [t('正在处理的请求', 'Requests in progress'), o?.running],
              [t('等待执行', 'Waiting'), o?.queued],
              [t('忙碌的工作区', 'Busy workspaces'), o?.active_identities],
              [t('后台任务运行中', 'Running jobs'), o?.running_jobs],
            ].map(([name, n]) => (
              <div key={name} className={hint}>
                {name}{' '}
                <b className="ml-1 text-base font-semibold text-foreground tabular-nums">
                  {n ?? t('待采集', 'Pending')}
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
              className={panel + ' flex flex-wrap items-center gap-x-6 gap-y-2 text-[0.8125rem]'}
            >
              <strong className={title}>{t('沙箱容器', 'Sandboxes')}</strong>
              {(
                [
                  ['shared_ready', t('共享', 'Shared')],
                  ['dedicated_active', t('独享', 'Dedicated')],
                  ['ephemeral_active', t('用完即释放', 'One-shot')],
                  ['warm_standby', t('已预热待用', 'On standby')],
                ] as const
              ).map(([key, label]) => (
                <span key={key}>
                  {label}{' '}
                  <b className="ml-1">{machines.reduce((n, m) => n + (m.pool?.[key] ?? 0), 0)}</b>
                </span>
              ))}
              <span className="ml-auto text-xs text-primary">
                {t('查看容器详情', 'Container details')} →
              </span>
            </a>
          )}
          {o?.node && (
            <div className={hint}>
              {t('服务启动以来，文件上传 ', 'Since startup · Uploaded ')}
              {bytes(o.node.upload_bytes)} · {t('下载 ', 'Downloaded ')}
              {bytes(o.node.download_bytes)} · {t('网关拒绝 ', 'Gateway rejections ')}
              {o.node.rejected}
            </div>
          )}
          <Executions data={d} compact />
        </>
      )}
    </>
  )
}
