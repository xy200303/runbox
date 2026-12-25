import { useState } from 'react'
import { Save, SlidersHorizontal, Undo2 } from 'lucide-react'
import { cache, refresh, request, useAdmin } from './api'
import { bytes, Pending, Problem, useAction, useAuth, useUI } from './ui'
import { Button } from './components/ui/button'
import { Dialog } from './components/ui/dialog'
import type { Usage } from './types'

type Source = 'identity' | 'namespace' | 'default' | 'gateway'
type Patch = Record<string, number | null>
interface Policy {
  namespace?: string
  identity_hash?: string
  kernel_available: boolean
  network_available: boolean
  usage?: Usage
  overrides: Record<string, number>
  effective: Record<string, number>
  sources: Record<string, Source>
}
type Field = [key: string, label: string, hint: string, max?: number]

export function invalidatePolicies() {
  return cache.invalidateQueries({
    predicate: ({ queryKey: [path] }) =>
      path === 'policies/default' || String(path).endsWith('/policy'),
  })
}

export function PolicyButton({
  path = 'policies/default',
  label,
  small,
}: {
  path?: string
  label: string
  small?: boolean
}) {
  const [open, setOpen] = useState(false)
  const { t } = useUI()
  return (
    <>
      <Button
        type="button"
        size={small ? 'sm' : 'default'}
        variant={small ? 'ghost' : 'outline'}
        onClick={() => setOpen(true)}
      >
        <SlidersHorizontal />
        {label}
      </Button>
      {open && (
        <Dialog
          wide
          title={label}
          closeLabel={t('关闭', 'Close')}
          onClose={() => setOpen(false)}
          description={t(
            '留空继承上级设置。保存后，新请求使用更新的策略，运行中的任务继续执行。',
            'Leave blank to inherit. New requests use updated policies. Running jobs continue.'
          )}
        >
          <PolicyEditor key={path} path={path} />
        </Dialog>
      )}
    </>
  )
}

function PolicyEditor({ path }: { path: string }) {
  const { can, cluster } = useAuth()
  const { t } = useUI()
  const writable = can('policies.write')
  const { data, error, isPending } = useAdmin<Policy>(path)
  const [edits, edit] = useState<Patch>({})
  const [rollback, undo] = useState<Patch | null>(null)
  const [saved, notify] = useState(false)
  const action = useAction()
  if (!data) return <Pending error={error} loading={isPending} />

  const source = {
    gateway: t('资源网关', 'Gateway'),
    default: t('默认策略', 'Default'),
    namespace: t('命名空间', 'Namespace'),
    identity: t('身份', 'Identity'),
  }
  const basic: Field[] = [
    [
      'max_identity_concurrency',
      t('单身份并行上限', 'Per-identity concurrency'),
      t('0 表示由调用方协调', '0 lets callers coordinate work'),
      4096,
    ],
    [
      'max_upload_bytes',
      t('单次上传上限', 'Upload limit'),
      t('字节，0 沿用部署上限', 'Bytes, 0 uses the deployment limit'),
    ],
    [
      'max_stdout_bytes',
      t('输出截取上限', 'Captured output'),
      t('字节，至少 1024 或填 0', 'Bytes, 1024 or more, or 0'),
      2147483647,
    ],
    [
      'max_timeout_seconds',
      t('执行超时', 'Execution timeout'),
      t('秒，0 沿用部署上限', 'Seconds, 0 uses the deployment limit'),
      9223372036,
    ],
  ]
  const sessionFields: Field[] = [
    [
      'max_session_idle_seconds',
      t('最长空闲时间', 'Maximum idle time'),
      t('秒，0 沿用会话设置', 'Seconds, 0 uses the session setting'),
      9223372036,
    ],
    [
      'max_session_lifetime_seconds',
      t('会话总时限', 'Maximum lifetime'),
      t('秒，受节点超时上限约束', 'Seconds, bounded by node timeout'),
      9223372036,
    ],
  ]
  const kernel: Field[] = [
    [
      'memory_high_bytes',
      t('内存回收阈值', 'Memory high'),
      t('字节，至少 4096 或填 0', 'Bytes, 4096 or more, or 0'),
    ],
    [
      'memory_max_bytes',
      t('内存上限', 'Memory limit'),
      t('字节，至少 4096 或填 0', 'Bytes, 4096 or more, or 0'),
    ],
    [
      'memory_swap_max_bytes',
      t('交换空间上限', 'Swap limit'),
      t('字节，0 禁用交换空间', 'Bytes, 0 disables swap'),
    ],
    [
      'cpu_millis',
      t('CPU 配额', 'CPU quota'),
      t('1000 对应 1 核，至少 10 或填 0', '1000 per core, at least 10 or 0'),
      2147483647,
    ],
    [
      'cpu_weight',
      t('CPU 权重', 'CPU weight'),
      t('1 至 10000，0 恢复默认值 100', '1 to 10000, 0 resets to 100'),
      10000,
    ],
    [
      'pids_max',
      t('进程与线程上限', 'Process and thread limit'),
      t('0 不增加限制', '0 adds no limit'),
      2147483647,
    ],
  ]
  const modes = [
    t('开放', 'Open'),
    t('禁网', 'Deny'),
    t('白名单', 'Allowlist'),
    t('仅公网', 'Public only'),
  ]
  const isolations = [
    t('共享常驻 (shared)', 'Shared warm (shared)'),
    t('按需单租户 (dedicated)', 'Per-identity (dedicated)'),
    t('一次性强隔离 (ephemeral)', 'One-shot (ephemeral)'),
  ]
  const runtimes = [
    t('runc (标准容器)', 'runc (standard OCI)'),
    t('runsc (gVisor 沙箱内核)', 'runsc (gVisor kernel)'),
  ]
  const poolFields: Field[] = [
    [
      'isolation_mode',
      t('容器隔离形态', 'Container isolation tier'),
      t('默认使用共享常驻容器', 'Defaults to the shared warm container'),
      2,
    ],
    [
      'container_runtime',
      t('容器运行时', 'Container runtime'),
      t('宿主机未安装 runsc 时自动回退 runc', 'Falls back to runc when runsc is absent'),
      1,
    ],
    [
      'idle_ttl_seconds',
      t('按需容器空闲回收', 'Dedicated idle TTL'),
      t('秒，0 沿用宿主机默认值', 'Seconds, 0 uses the host default'),
      86400,
    ],
  ]
  const network: Field[] = [
    [
      'network_mode',
      t('访问范围', 'Access'),
      t('白名单由执行节点配置', 'Allowlist configured by the worker'),
      3,
    ],
    [
      'network_ingress_bytes_per_second',
      t('下载带宽', 'Ingress rate'),
      t('字节/秒，0 不限速', 'Bytes/s, 0 removes the cap'),
      10000000000,
    ],
    [
      'network_egress_bytes_per_second',
      t('上传带宽', 'Egress rate'),
      t('字节/秒，0 不限速', 'Bytes/s, 0 removes the cap'),
      10000000000,
    ],
  ]
  const net = data.usage?.network
  const hasNetworkOverride = network.some(([key]) => key in data.overrides)
  const hasKernelOverride = kernel.some(([key]) => key in data.overrides)
  function change(k: string, value: number | null) {
    const next = { ...edits }
    if (value === (data?.overrides[k] ?? null)) delete next[k]
    else next[k] = value
    notify(false)
    edit(next)
  }
  async function apply(patch: Patch) {
    if (!data) return
    const before: Patch = {}
    for (const k of Object.keys(patch)) before[k] = data.overrides[k] ?? null
    const next = await request<Policy>(path, 'PATCH', patch)
    cache.setQueryData([path], next)
    edit({})
    undo(before)
    notify(true)
    void invalidatePolicies()
    void refresh('nodes', 'audit')
  }
  const row = ([key, label, hint, max]: Field, unavailable = false) => {
    const value = data.effective[key]
    const enumOptions =
      key === 'network_mode'
        ? modes
        : key === 'isolation_mode'
          ? isolations
          : key === 'container_runtime'
            ? runtimes
            : null
    const display =
      enumOptions && value != null
        ? enumOptions[value]
        : key.endsWith('_bytes_per_second') && value > 0
          ? bytes(value) + '/s'
          : value == null
            ? t('未设置', 'Unset')
            : key.endsWith('_bytes') && value > 0
              ? bytes(value)
              : value
    return (
      <div key={key} className="setting">
        <label htmlFor={'policy-' + key}>
          {label}
          <small>{hint}</small>
        </label>
        <div className="effective">
          <strong title={value == null ? undefined : String(value)}>{display}</strong>
          <small>{source[data.sources[key]] ?? t('部署上限', 'Deployment')}</small>
        </div>
        {enumOptions ? (
          <select
            id={'policy-' + key}
            disabled={!writable || unavailable || action.pending}
            value={(key in edits ? edits[key] : data.overrides[key]) ?? ''}
            onChange={(e) => change(key, e.target.value === '' ? null : Number(e.target.value))}
          >
            <option value="">{t('继承', 'Inherit')}</option>
            {enumOptions.map((name, n) => (
              <option key={n} value={n}>
                {name}
              </option>
            ))}
          </select>
        ) : (
          <input
            type="number"
            min={0}
            step={1}
            max={max ?? Number.MAX_SAFE_INTEGER}
            id={'policy-' + key}
            disabled={!writable || unavailable || action.pending}
            placeholder={t('继承', 'Inherit')}
            value={(key in edits ? edits[key] : data.overrides[key]) ?? ''}
            onChange={(e) => change(key, e.target.value === '' ? null : Number(e.target.value))}
          />
        )}
      </div>
    )
  }
  return (
    <form
      className="policy"
      onSubmit={(e) => {
        e.preventDefault()
        void action.run(() => apply(edits))
      }}
    >
      <div className="policy-heading">
        <span>
          {data.namespace ||
            (data.identity_hash ? t('未分组', 'Unscoped') : t('全部身份', 'All identities'))}
          {data.identity_hash && (
            <code title={data.identity_hash}> / {data.identity_hash.slice(0, 12)}…</code>
          )}
        </span>
        <span>{t('生效值与来源', 'Effective / source')}</span>
        <span>{writable ? t('本层设置', 'Override') : t('只读', 'Read only')}</span>
      </div>
      {basic.map((f) => row(f))}
      <details open={poolFields.some(([k]) => k in data.overrides) || undefined}>
        <summary>{t('三态容器池', 'Container pool')}</summary>
        {poolFields.map((f) => row(f))}
      </details>
      <details open={sessionFields.some(([k]) => k in data.overrides) || undefined}>
        <summary>{t('可复用会话', 'Interpreter sessions')}</summary>
        {sessionFields.map((f) => row(f))}
      </details>
      <details open={hasKernelOverride || undefined}>
        <summary>
          {t('内核资源限制', 'Kernel limits')}{' '}
          <small>{data.kernel_available ? 'cgroup v2' : t('暂不可用', 'Unavailable')}</small>
        </summary>
        {data.usage && (
          <p className="muted">
            {t('当前内存', 'Memory')} {bytes(data.usage.memory_bytes)} · {t('进程与线程', 'Tasks')}{' '}
            {data.usage.pids ?? '—'}
            <br />
            {t('内存回收', 'Memory high')} {data.usage.memory_high_events ?? '—'} · OOM{' '}
            {data.usage.oom_kills ?? '—'} · {t('进程上限触发', 'PID limit events')}{' '}
            {data.usage.pid_limit_events ?? '—'}
            <br />
            {t('CPU 累计', 'CPU time')}{' '}
            {data.usage.cpu_usage_us == null
              ? '—'
              : (data.usage.cpu_usage_us / 1e6).toFixed(2) + ' s'}{' '}
            · {t('节流', 'Throttled')}{' '}
            {data.usage.cpu_throttled_us == null
              ? '—'
              : (data.usage.cpu_throttled_us / 1e6).toFixed(2) + ' s'}
          </p>
        )}
        {!data.kernel_available && (
          <p className="warning">
            {t(
              '此范围缺少已委派的 cgroup v2，无法设置内核限制。',
              'This scope needs a delegated cgroup v2 subtree to enforce kernel limits.'
            )}
          </p>
        )}
        {kernel.map((f) => row(f, !data.kernel_available))}
        {!data.kernel_available && writable && hasKernelOverride && (
          <Button
            type="button"
            variant="outline"
            disabled={action.pending}
            onClick={() => {
              const next = { ...edits }
              for (const [k] of kernel) if (k in data.overrides) next[k] = null
              edit(next)
              notify(false)
            }}
          >
            {t('清除本层内核限制', 'Clear kernel overrides')}
          </Button>
        )}
      </details>
      <details open={hasNetworkOverride || undefined}>
        <summary>
          {t('进程网络', 'Process network')}{' '}
          <small>{data.network_available ? 'eBPF' : t('暂不可用', 'Unavailable')}</small>
        </summary>
        {net && (
          <div className="muted">
            <p>
              {t('当前应用', 'Applied')} · {modes[net.mode]}
            </p>
            <p>
              {t('接收 / 发送', 'Received / sent')}　{bytes(net.ingress_bytes)} /{' '}
              {bytes(net.egress_bytes)}
            </p>
            <p>
              {t('丢弃 / 其中限速', 'Dropped / rate limited')}　
              {bytes(net.ingress_dropped_bytes + net.egress_dropped_bytes)} /{' '}
              {bytes(net.ingress_throttled_bytes + net.egress_throttled_bytes)}
            </p>
          </div>
        )}
        {!data.network_available && (
          <p className="warning">
            {t(
              '此范围的节点未全部启用网络过滤。',
              'Network filtering is unavailable on one or more workers.'
            )}
          </p>
        )}
        {network.map((f) => row(f, !data.network_available))}
        {!data.network_available && writable && hasNetworkOverride && (
          <Button
            variant="outline"
            type="button"
            disabled={action.pending}
            onClick={() => {
              const next = { ...edits }
              for (const [k] of network) if (k in data.overrides) next[k] = null
              edit(next)
              notify(false)
            }}
          >
            {t('清除本层网络限制', 'Clear network overrides')}
          </Button>
        )}
      </details>
      <Problem error={action.error || error} />
      {writable && (
        <div className="actions">
          {saved && (
            <span className="success me-auto" role="status">
              {cluster
                ? t('已保存，等待节点确认。', 'Saved. Awaiting worker confirmation.')
                : t('策略已生效。', 'Policy applied.')}
            </span>
          )}
          {rollback && (
            <Button
              type="button"
              variant="outline"
              disabled={action.pending}
              onClick={() => void action.run(() => apply(rollback))}
            >
              <Undo2 />
              {t('恢复上次策略', 'Restore previous')}
            </Button>
          )}
          <Button type="submit" disabled={action.pending || !Object.keys(edits).length}>
            <Save />
            {t('保存策略', 'Save policy')}
          </Button>
        </div>
      )}
    </form>
  )
}

// A policy writer may have no permission to list other users or jobs.
export function PolicyLookup() {
  const { t } = useUI()
  const { session } = useAuth()
  const [ns, setNS] = useState(session.namespaces?.[0] || '')
  const [hash, setHash] = useState('')
  const valid = /^[A-Za-z0-9_.-]{1,128}$/.test(ns) && ns !== '.' && ns !== '..'
  return (
    <section className="panel p-5 space-y-4">
      <label>
        {t('命名空间', 'Namespace')}
        {session.namespaces?.length ? (
          <select value={ns} onChange={(e) => setNS(e.target.value)}>
            {session.namespaces.map((n) => (
              <option key={n}>{n}</option>
            ))}
          </select>
        ) : (
          <input value={ns} onChange={(e) => setNS(e.target.value.trim())} maxLength={128} />
        )}
      </label>
      {valid && (
        <PolicyButton
          path={'namespaces/' + ns + '/policy'}
          label={t('命名空间策略', 'Namespace policy')}
        />
      )}
      <label>
        {t('身份哈希', 'Identity hash')}
        <input value={hash} maxLength={64} onChange={(e) => setHash(e.target.value.trim())} />
      </label>
      {/^[0-9a-f]{64}$/.test(hash) && (
        <PolicyButton
          path={'identities/' + hash + '/policy'}
          label={t('身份策略', 'Identity policy')}
        />
      )}
    </section>
  )
}
