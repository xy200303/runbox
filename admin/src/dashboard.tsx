import { Activity, Boxes, Clock3, Layers, ListChecks, Plus, Server } from 'lucide-react'
import {
  Area,
  AreaChart,
  CartesianGrid,
  ResponsiveContainer,
  Tooltip,
  XAxis,
  YAxis,
} from 'recharts'
import { Card, CardContent, CardHeader, CardTitle } from './components/ui/card'
import { Button } from './components/ui/button'
import { useAdmin } from './api'
import { NodeTable } from './nodes'
import { PartialNotice, Tasks } from './workloads'
import { Pending, Title, bytes, useUI, useAuth } from './ui'
import type { Overview, Worker } from './types'

type Sample = { time: string; running: number; queued: number }

function Meter({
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
    <div className="meter">
      <div className="flex justify-between gap-2">
        <span>{label}</span>
        <span>
          {used != null ? unit(used) : '—'}
          {total ? ' / ' + unit(total) : ''}
        </span>
      </div>
      {ratio !== null && (
        <div
          className={'usage-track ' + (ratio > 90 ? 'warning' : '')}
          role="meter"
          aria-label={label}
          aria-valuenow={Math.round(ratio)}
          aria-valuemin={0}
          aria-valuemax={100}
        >
          <span style={{ width: ratio + '%' }} />
        </div>
      )}
    </div>
  )
}

export default function Dashboard({ series }: { series: Sample[] }) {
  const { t } = useUI()
  const { cluster: controller, session, can } = useAuth()
  const cluster = controller && can('nodes.read')
  const workload = useAdmin<Overview>('overview', !cluster, 15000)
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
  const counters = cluster
    ? online.flatMap((w) => (w.gateway ? [w.gateway] : []))
    : host?.gateway
      ? [host.gateway]
      : []
  const sum = (k: 'admitted' | 'rejected' | 'waited' | 'wait_us') =>
    counters.reduce((n, item) => n + item[k], 0)
  const decisions = sum('admitted') + sum('rejected')
  const gateway = counters.length > 0 && (
    <p className="hint">
      {t('平均排队', 'Mean queue wait')}{' '}
      {sum('waited') ? (sum('wait_us') / sum('waited') / 1000).toFixed(2) + ' ms' : '—'}　·　
      {t('拒绝率', 'Rejection rate')}{' '}
      {decisions ? ((sum('rejected') / decisions) * 100).toFixed(2) + '%' : '—'}
      <br />
      {t('在线节点自启动以来累计', 'Since each online Worker started')}
    </p>
  )
  const stats = [
    {
      title: t('运行中的操作', 'Running operations'),
      value: cluster ? total('running') : overview?.running,
      icon: Activity,
    },
    {
      title: t('等待中的操作', 'Queued operations'),
      value: cluster ? total('queued') : overview?.queued,
      icon: Clock3,
    },
    {
      title: cluster ? t('已分配身份', 'Assigned identities') : t('活跃身份', 'Active identities'),
      value: cluster ? total('assignments') : overview?.active_identities,
      icon: Layers,
    },
    {
      title: cluster ? t('可调度节点', 'Schedulable Workers') : t('后台任务', 'Running jobs'),
      value: cluster ? ready.length + ' / ' + workers.length : overview?.running_jobs,
      icon: cluster ? Boxes : ListChecks,
    },
  ]
  return (
    <>
      <Title
        title={t('运行概览', 'Overview')}
        description={
          cluster
            ? t('查看各 Worker 的负载与调度状态。', 'Monitor load and placement across Workers.')
            : session.namespaces?.length
              ? session.namespaces.join(', ')
              : controller
                ? t('查看已授权工作区的活动。', 'Monitor authorized workspaces.')
                : t('查看本机工作区和资源用量。', 'Monitor local workspaces and resource usage.')
        }
      >
        {cluster ? (
          <Button asChild>
            <a href="#nodes">
              <Plus />
              {t('管理节点', 'Manage nodes')}
            </a>
          </Button>
        ) : (
          can('settings.read') && (
            <Button variant="outline" asChild>
              <a href="#settings">
                <Server />
                {t('资源配置', 'Resource settings')}
              </a>
            </Button>
          )
        )}
      </Title>
      <Pending loading={query.isPending} error={query.error} />
      {overview?.partial && <PartialNotice />}
      {query.data && (
        <>
          <div className="metrics-grid">
            {stats.map((item) => (
              <Card key={item.title} className="gap-3 py-5 shadow-xs">
                <CardHeader className="px-5 flex items-center justify-between">
                  <CardTitle className="text-sm font-medium">{item.title}</CardTitle>
                  <item.icon className="size-4 text-muted-foreground" />
                </CardHeader>
                <CardContent className="px-5">
                  <strong className="metric">{item.value ?? '—'}</strong>
                </CardContent>
              </Card>
            ))}
          </div>
          <div className={'trend-grid ' + (!cluster && !host ? 'single' : '')}>
            <Card className="shadow-xs gap-5 min-w-0">
              <CardHeader>
                <CardTitle>{t('并发趋势', 'Concurrency')}</CardTitle>
                <div className="legend">
                  <span>{t('运行', 'Running')}</span>
                  <span>{t('等待', 'Queued')}</span>
                </div>
              </CardHeader>
              <CardContent className="chart">
                <ResponsiveContainer width="100%" height="100%" minWidth={0}>
                  <AreaChart data={series} margin={{ left: 0, top: 8, right: 12, bottom: 0 }}>
                    <defs>
                      <linearGradient id="blue" x1="0" y1="0" x2="0" y2="1">
                        <stop offset="0" stopColor="var(--blue)" stopOpacity=".28" />
                        <stop offset="1" stopColor="var(--blue)" stopOpacity=".015" />
                      </linearGradient>
                    </defs>
                    <CartesianGrid stroke="var(--border)" vertical={false} strokeDasharray="3 4" />
                    <XAxis
                      dataKey="time"
                      axisLine={false}
                      tickLine={false}
                      tickMargin={12}
                      minTickGap={38}
                      fontSize={11}
                    />
                    <YAxis
                      allowDecimals={false}
                      domain={[0, (mx: number) => Math.max(4, mx)]}
                      width={30}
                      axisLine={false}
                      tickLine={false}
                      fontSize={11}
                    />
                    <Tooltip
                      contentStyle={{
                        background: 'var(--card)',
                        border: '1px solid var(--border)',
                        borderRadius: 8,
                      }}
                    />
                    <Area
                      dataKey="queued"
                      name={t('等待', 'Queued')}
                      stroke="#e69b2d"
                      fill="#e69b2d"
                      fillOpacity={0.12}
                      strokeWidth={2}
                      isAnimationActive={false}
                    />
                    <Area
                      dataKey="running"
                      name={t('运行', 'Running')}
                      stroke="var(--blue)"
                      fill="url(#blue)"
                      strokeWidth={2}
                      dot={series.length === 1}
                      isAnimationActive={false}
                    />
                  </AreaChart>
                </ResponsiveContainer>
              </CardContent>
            </Card>
            {cluster ? (
              <Card className="shadow-xs">
                <CardHeader>
                  <CardTitle>{t('节点资源', 'Worker resources')}</CardTitle>
                </CardHeader>
                <CardContent className="grid gap-5">
                  {online.length ? (
                    online
                      .slice(0, 4)
                      .map((n) => (
                        <Meter
                          key={n.node_id}
                          label={n.endpoint.replace('https://', '')}
                          used={n.container?.memory_bytes}
                          total={n.container?.memory_limit}
                        />
                      ))
                  ) : (
                    <p className="muted">
                      {t('暂无可用的节点心跳。', 'Waiting for Worker heartbeats.')}
                    </p>
                  )}
                  {online.length === 1 && (
                    <>
                      <Meter
                        label={t('进程', 'Processes')}
                        used={online[0].container?.pids}
                        total={online[0].container?.pid_limit}
                        unit={String}
                      />
                      {online[0].volume?.available && (
                        <Meter
                          label={t('存储', 'Disk')}
                          used={online[0].volume.bytes_total - online[0].volume.bytes_free}
                          total={online[0].volume.bytes_total}
                        />
                      )}
                    </>
                  )}
                  {online.some((n) => n.pool) && (
                    <p className="hint">
                      {t('容器池合计', 'Pool totals')} · shared{' '}
                      {online.reduce((acc, n) => acc + (n.pool?.shared_ready ?? 0), 0)} · dedicated{' '}
                      {online.reduce((acc, n) => acc + (n.pool?.dedicated_active ?? 0), 0)} ·
                      ephemeral{' '}
                      {online.reduce((acc, n) => acc + (n.pool?.ephemeral_active ?? 0), 0)} · warm{' '}
                      {online.reduce((acc, n) => acc + (n.pool?.warm_standby ?? 0), 0)}
                    </p>
                  )}
                  {gateway}
                  {online.length > 1 && (
                    <p className="hint">
                      {t(
                        '显示最多 4 个在线节点的内存用量。',
                        'Memory usage for up to four online Workers.'
                      )}
                    </p>
                  )}
                  {workers.some((n) => n.status === 'pending') && (
                    <a className="link" href="#nodes">
                      {workers.filter((n) => n.status === 'pending').length}{' '}
                      {t('个节点等待审批', 'pending approval')}
                    </a>
                  )}
                </CardContent>
              </Card>
            ) : (
              host && (
                <Card className="shadow-xs">
                  <CardHeader>
                    <CardTitle>{t('容器与存储', 'Container and volume')}</CardTitle>
                  </CardHeader>
                  <CardContent className="grid gap-4">
                    <Meter
                      label={t('内存', 'Memory')}
                      used={info?.memory_bytes}
                      total={info?.memory_limit}
                    />
                    <Meter
                      label={t('进程', 'Processes')}
                      used={info?.pids}
                      total={info?.pid_limit}
                      unit={String}
                    />
                    <Meter
                      label={t('存储', 'Disk')}
                      used={volume?.available ? volume.bytes_total - volume.bytes_free : undefined}
                      total={volume?.bytes_total}
                    />
                    <div className="flex justify-between muted">
                      <span>
                        {t('上传', 'Upload')} {bytes(host.upload_bytes)}
                      </span>
                      <span>
                        {t('下载', 'Download')} {bytes(host.download_bytes)}
                      </span>
                    </div>
                    {host.pool && (
                      <p className="hint">
                        {host.pool.image} (
                        {host.pool.image_ready
                          ? t('镜像就绪', 'image ready')
                          : t('镜像准备中', 'image pending')}
                        {host.pool.gvisor_available ? ', gVisor' : ''})
                        <br />
                        shared {host.pool.shared_ready} · dedicated {host.pool.dedicated_active} ·
                        ephemeral {host.pool.ephemeral_active} · warm {host.pool.warm_standby}/
                        {host.pool.warm_target}
                      </p>
                    )}
                    <p className="hint">
                      {t('拒绝', 'Rejected')} {host.rejected}　{t('取消', 'Canceled')}{' '}
                      {host.canceled}
                    </p>
                    {online.some((n) => n.pool) && (
                      <p className="hint">
                        {t('容器池合计', 'Pool totals')} · shared{' '}
                        {online.reduce((acc, n) => acc + (n.pool?.shared_ready ?? 0), 0)} ·
                        dedicated{' '}
                        {online.reduce((acc, n) => acc + (n.pool?.dedicated_active ?? 0), 0)} ·
                        ephemeral{' '}
                        {online.reduce((acc, n) => acc + (n.pool?.ephemeral_active ?? 0), 0)} · warm{' '}
                        {online.reduce((acc, n) => acc + (n.pool?.warm_standby ?? 0), 0)}
                      </p>
                    )}
                    {gateway}
                    {volume?.allocation_blocked && (
                      <p className="warning">
                        {t(
                          '存储余量不足，已暂停新分配。',
                          'Low volume space. New allocations paused.'
                        )}
                      </p>
                    )}
                  </CardContent>
                </Card>
              )
            )}
          </div>
          {cluster ? (
            <section className="panel">
              <h2>{t('节点状态', 'Worker status')}</h2>
              <NodeTable nodes={workers.slice(0, 6)} />
            </section>
          ) : (
            <Tasks compact />
          )}
        </>
      )}
    </>
  )
}
