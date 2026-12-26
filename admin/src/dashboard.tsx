import {
  Activity,
  Clock3,
  Layers,
  ListChecks,
  Network,
  Plus,
  SlidersHorizontal,
} from 'lucide-react'
import {
  Area,
  AreaChart,
  CartesianGrid,
  ResponsiveContainer,
  Tooltip,
  XAxis,
  YAxis,
} from 'recharts'
import { Button } from './components/ui/button'
import { useAdmin } from './api'
import { NodeTable } from './nodes'
import { PartialNotice, Tasks } from './workloads'
import { Pending, bytes, useUI, useAuth, useGroupScope } from './ui'
import type { Overview, PoolStats, Worker } from './types'

type Sample = { time: string; running: number; queued: number }

const cardClass =
  'min-w-0 rounded-2xl border border-solid border-border/85 bg-card p-4 shadow-[0_1px_3px_rgb(15_23_42/0.03),0_1px_2px_rgb(15_23_42/0.02)] md:p-5'

function ResourceTile({
  label,
  used,
  total,
  unit = bytes,
}: {
  label: string
  used?: number
  total?: number
  unit?: (n: number) => string
}) {
  const ratio = used != null && total ? Math.max(0, Math.min(100, (used * 100) / total)) : null
  return (
    <div className="flex flex-col gap-2 rounded-xl bg-muted/60 p-3.5">
      <div className="flex items-center justify-between gap-2 text-[0.8125rem]">
        <span className="text-muted-foreground">{label}</span>
        <strong className="font-medium tabular-nums">
          {used != null ? unit(used) : '—'}
          {total ? ' / ' + unit(total) : ''}
        </strong>
      </div>
      {ratio !== null && (
        <div
          className="h-1.5 overflow-hidden rounded-full bg-border"
          role="meter"
          aria-label={label}
          aria-valuenow={Math.round(ratio)}
          aria-valuemin={0}
          aria-valuemax={100}
        >
          <div
            className={`h-full rounded-full ${ratio > 90 ? 'bg-warning' : 'bg-primary'}`}
            style={{ width: ratio + '%' }}
          />
        </div>
      )}
    </div>
  )
}

function PoolStrip({ pool }: { pool: PoolStats }) {
  const { t } = useUI()
  return (
    <section className="grid gap-3 rounded-2xl border border-solid border-border/85 bg-card p-4 shadow-[0_1px_3px_rgb(15_23_42/0.03),0_1px_2px_rgb(15_23_42/0.02)] md:px-5">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex flex-wrap items-center gap-2">
          <Layers className="size-4 text-primary" />
          <strong className="text-sm font-semibold">
            {t('宿主机三态容器池', 'Container pool')}
          </strong>
          {pool.image && (
            <code className="rounded-md bg-muted px-1.5 py-0.5 text-xs text-muted-foreground">
              {pool.image}
            </code>
          )}
        </div>
        <div className="flex flex-wrap items-center gap-2 text-xs text-muted-foreground">
          <span className={pool.docker_available ? 'text-success' : 'text-destructive'}>
            Docker: {pool.docker_available ? t('可用', 'Ready') : t('不可用', 'Offline')}
          </span>
          <span>·</span>
          <span className={pool.gvisor_available ? 'text-success' : 'text-muted-foreground'}>
            gVisor: {pool.gvisor_available ? t('可用', 'Ready') : t('未启用', 'Off')}
          </span>
          <span>·</span>
          <span className={pool.image_ready ? 'text-success' : 'text-warning'}>
            {pool.image_ready
              ? t('镜像就绪', 'Image ready')
              : pool.image_pulling
                ? t('镜像拉取中', 'Pulling')
                : t('未就绪', 'Pending')}
          </span>
        </div>
      </div>
      <div className="grid grid-cols-2 gap-2.5 @3xl/content:grid-cols-4">
        {(
          [
            [t('共享常驻就绪', 'Warm shared'), String(pool.shared_ready)],
            [t('独享活跃容器', 'Dedicated'), String(pool.dedicated_active)],
            [t('一次性活跃容器', 'Ephemeral'), String(pool.ephemeral_active)],
            [
              t('预热备用池', 'Warm standby'),
              pool.warm_target
                ? `${pool.warm_standby} / ${pool.warm_target}`
                : String(pool.warm_standby),
            ],
          ] as const
        ).map(([label, val]) => (
          <div
            key={label}
            className="flex items-baseline justify-between rounded-xl bg-muted/55 px-3.5 py-2.5"
          >
            <span className="text-xs text-muted-foreground">{label}</span>
            <strong className="text-base font-semibold tabular-nums">{val}</strong>
          </div>
        ))}
      </div>
    </section>
  )
}

export default function Dashboard({ series }: { series: Sample[] }) {
  const { t, dark } = useUI()
  const { cluster: controller, session, can } = useAuth()
  const { group } = useGroupScope()
  const cluster = controller && can('nodes.read') && !group
  const overviewPath = group ? 'overview?group=' + encodeURIComponent(group) : 'overview'
  const workload = useAdmin<Overview>(overviewPath, !cluster, 15000)
  const nodes = useAdmin<{ nodes: Worker[] }>('nodes', cluster, 15000)
  const workers = nodes.data?.nodes ?? []
  const online = workers.filter(
    (n) => n.last_heartbeat && (n.status === 'ready' || n.status === 'draining')
  )
  const ready = online.filter((n) => n.status === 'ready' && !n.volume?.allocation_blocked)
  const total = (key: 'running' | 'queued' | 'assignments') =>
    workers.reduce((n, w) => n + w[key], 0)
  const overview = workload.data
  const host = overview?.node
  const info = host?.container
  const volume = host?.volume
  const query = cluster ? nodes : workload

  const chartPrimary = dark ? '#9baeff' : '#4054dc'
  const chartAmber = dark ? '#ffc266' : '#e69b2d'
  const chartBorder = dark ? '#343e53' : '#e2e6ef'
  const chartMuted = dark ? '#abb6cd' : '#606a80'

  const clusterPool: PoolStats | null =
    cluster && online.some((n) => n.pool)
      ? {
          docker_available: online.some((n) => n.pool?.docker_available),
          gvisor_available: online.some((n) => n.pool?.gvisor_available),
          image: online.find((n) => n.pool?.image)?.pool?.image ?? '',
          image_ready: online.every((n) => !n.pool || n.pool.image_ready),
          image_pulling: online.some((n) => n.pool?.image_pulling),
          shared_ready: online.reduce((acc, n) => acc + (n.pool?.shared_ready ?? 0), 0),
          dedicated_active: online.reduce((acc, n) => acc + (n.pool?.dedicated_active ?? 0), 0),
          ephemeral_active: online.reduce((acc, n) => acc + (n.pool?.ephemeral_active ?? 0), 0),
          warm_standby: online.reduce((acc, n) => acc + (n.pool?.warm_standby ?? 0), 0),
          warm_target: online.reduce((acc, n) => acc + (n.pool?.warm_target ?? 0), 0),
        }
      : null

  const stats = [
    {
      title: t('运行中', 'Running'),
      value: cluster ? total('running') : overview?.running,
      icon: <Activity />,
    },
    {
      title: t('排队中', 'Queued'),
      value: cluster ? total('queued') : overview?.queued,
      icon: <Clock3 />,
    },
    {
      title: cluster
        ? t('已分配工作区', 'Assigned workspaces')
        : t('活跃工作区', 'Active workspaces'),
      value: cluster ? total('assignments') : overview?.active_identities,
      icon: <Layers />,
    },
    {
      title: cluster ? t('可调度节点', 'Schedulable nodes') : t('后台任务', 'Background jobs'),
      value: cluster ? `${ready.length} / ${workers.length}` : overview?.running_jobs,
      icon: cluster ? <Network /> : <ListChecks />,
    },
  ]

  return (
    <div className="grid min-w-0 grid-cols-1 gap-4">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div className="flex flex-wrap items-center gap-2.5">
          <h1 className="m-0 text-xl font-semibold tracking-tight">{t('运行概览', 'Overview')}</h1>
          {group ? (
            <span className="rounded-full bg-accent px-2.5 py-0.5 text-xs font-medium text-primary">
              {group}
            </span>
          ) : session.namespaces?.length ? (
            <span className="rounded-full bg-accent px-2.5 py-0.5 text-xs font-medium text-primary">
              {session.namespaces.join(', ')}
            </span>
          ) : null}
        </div>
        <div className="flex items-center gap-2">
          {cluster ? (
            <Button render={<a href="#nodes" />}>
              <Plus />
              {t('管理节点', 'Manage nodes')}
            </Button>
          ) : (
            can('settings.read') && (
              <Button variant="outline" render={<a href="#settings" />}>
                <SlidersHorizontal />
                {t('资源配置', 'Resource settings')}
              </Button>
            )
          )}
        </div>
      </div>

      <Pending loading={query.isPending} error={query.error} />
      {overview?.partial && <PartialNotice />}

      {query.data && (
        <>
          <dl className="m-0 grid grid-cols-2 gap-3.5 @4xl/content:grid-cols-4">
            {stats.map(({ title, icon, value }) => (
              <div key={title} className={cardClass}>
                <dt className="flex items-center justify-between gap-2 text-[0.8125rem] font-medium text-muted-foreground">
                  <span className="truncate">{title}</span>
                  <span className="grid size-8.5 shrink-0 place-items-center rounded-xl bg-accent/85 text-primary [&_svg]:size-4">
                    {icon}
                  </span>
                </dt>
                <dd className="m-0 mt-2.5 text-2xl font-semibold tracking-tight tabular-nums">
                  {value ?? '—'}
                </dd>
              </div>
            ))}
          </dl>

          {clusterPool ? (
            <PoolStrip pool={clusterPool} />
          ) : (
            host?.pool && <PoolStrip pool={host.pool} />
          )}

          <div
            className={`grid min-w-0 grid-cols-1 gap-4 ${cluster || host ? '@4xl/content:grid-cols-[1.65fr_1fr]' : ''}`}
          >
            <section className={cardClass}>
              <div className="mb-3 flex items-center justify-between gap-2">
                <h2 className="m-0 text-base font-semibold tracking-tight">
                  {t('并发趋势', 'Concurrency')}
                </h2>
                <div className="flex items-center gap-4 text-xs text-muted-foreground">
                  <span className="inline-flex items-center gap-1.5">
                    <span className="size-2 rounded-xs bg-primary" />
                    {t('运行中', 'Running')}
                  </span>
                  <span className="inline-flex items-center gap-1.5">
                    <span className="size-2 rounded-xs bg-[#e69b2d]" />
                    {t('排队中', 'Queued')}
                  </span>
                </div>
              </div>
              <div className="h-[236px]">
                <ResponsiveContainer width="100%" height="100%" minWidth={0}>
                  <AreaChart data={series} margin={{ left: 0, top: 8, right: 12, bottom: 0 }}>
                    <defs>
                      <linearGradient id="runbox-fill" x1="0" y1="0" x2="0" y2="1">
                        <stop offset="0" stopColor={chartPrimary} stopOpacity=".24" />
                        <stop offset="1" stopColor={chartPrimary} stopOpacity=".01" />
                      </linearGradient>
                    </defs>
                    <CartesianGrid stroke={chartBorder} vertical={false} strokeDasharray="3 4" />
                    <XAxis
                      dataKey="time"
                      axisLine={false}
                      tickLine={false}
                      tickMargin={10}
                      minTickGap={38}
                      fontSize={11}
                      tick={{ fill: chartMuted }}
                    />
                    <YAxis
                      allowDecimals={false}
                      domain={[0, (mx: number) => Math.max(4, mx)]}
                      width={28}
                      axisLine={false}
                      tickLine={false}
                      fontSize={11}
                      tick={{ fill: chartMuted }}
                    />
                    <Tooltip
                      contentStyle={{
                        background: 'var(--popover)',
                        border: '1px solid var(--border)',
                        borderRadius: 10,
                        fontSize: 12.5,
                      }}
                    />
                    <Area
                      dataKey="queued"
                      name={t('排队中', 'Queued')}
                      stroke={chartAmber}
                      fill={chartAmber}
                      fillOpacity={0.14}
                      strokeWidth={2}
                      isAnimationActive={false}
                    />
                    <Area
                      dataKey="running"
                      name={t('运行中', 'Running')}
                      stroke={chartPrimary}
                      fill="url(#runbox-fill)"
                      strokeWidth={2}
                      dot={series.length === 1}
                      isAnimationActive={false}
                    />
                  </AreaChart>
                </ResponsiveContainer>
              </div>
            </section>

            {cluster ? (
              <section className={`${cardClass} flex flex-col gap-3`}>
                <div className="flex items-center justify-between gap-2">
                  <h2 className="m-0 text-base font-semibold tracking-tight">
                    {t('节点内存', 'Node memory')}
                  </h2>
                  {workers.some((n) => n.status === 'pending') && (
                    <a
                      className="text-xs font-medium text-primary no-underline hover:underline"
                      href="#nodes"
                    >
                      {workers.filter((n) => n.status === 'pending').length}{' '}
                      {t('待审批', 'pending')}
                    </a>
                  )}
                </div>
                {online.length ? (
                  online
                    .slice(0, 4)
                    .map((n) => (
                      <ResourceTile
                        key={n.node_id}
                        label={n.endpoint.replace('https://', '')}
                        used={n.container?.memory_bytes}
                        total={n.container?.memory_limit}
                      />
                    ))
                ) : (
                  <div className="py-6 text-center text-sm text-muted-foreground">
                    {t('暂无在线节点', 'No online nodes')}
                  </div>
                )}
              </section>
            ) : (
              host && (
                <section className={`${cardClass} flex flex-col gap-3`}>
                  <h2 className="m-0 text-base font-semibold tracking-tight">
                    {t('容器与磁盘', 'Container & disk')}
                  </h2>
                  <ResourceTile
                    label={t('容器内存', 'Memory')}
                    used={info?.memory_bytes}
                    total={info?.memory_limit}
                  />
                  <ResourceTile
                    label={t('进程数', 'Processes')}
                    used={info?.pids}
                    total={info?.pid_limit}
                    unit={String}
                  />
                  <ResourceTile
                    label={t('磁盘用量', 'Disk')}
                    used={volume?.available ? volume.bytes_total - volume.bytes_free : undefined}
                    total={volume?.bytes_total}
                  />
                  <div className="mt-auto flex items-center justify-between pt-1 text-xs text-muted-foreground tabular-nums">
                    <span>
                      {t('上传', 'Upload')} {bytes(host.upload_bytes)}
                    </span>
                    <span>
                      {t('下载', 'Download')} {bytes(host.download_bytes)}
                    </span>
                  </div>
                  {volume?.allocation_blocked && (
                    <div className="text-xs font-medium text-destructive">
                      {t('存储空间不足，已暂停分配。', 'Low disk space. Allocations paused.')}
                    </div>
                  )}
                </section>
              )
            )}
          </div>

          {cluster ? (
            <NodeTable
              title={t('节点状态', 'Worker status')}
              headingLevel="h2"
              nodes={workers.slice(0, 6)}
              actions={
                <Button variant="link" size="link" render={<a href="#nodes" />}>
                  {t('查看全部', 'View all')}
                </Button>
              }
            />
          ) : (
            <Tasks compact />
          )}
        </>
      )}
    </div>
  )
}
