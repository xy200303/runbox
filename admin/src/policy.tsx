import { useState } from 'react'
import { ChevronDown, Save, SlidersHorizontal, Undo2 } from 'lucide-react'
import { toast } from 'sonner'
import { cache, refresh, request, useAdmin } from './api'
import { Field, FormDialog } from './components/modals'
import { Button } from './components/ui/button'
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from './components/ui/collapsible'
import { Input } from './components/ui/input'
import { Select } from './components/ui/select'
import { bytes, Pending, useAction, useAuth, useUI } from './ui'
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
type FieldSpec = [key: string, label: string, hint: string, max?: number]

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
  return (
    <>
      <Button
        type="button"
        size={small ? 'link' : 'default'}
        variant={small ? 'link' : 'outline'}
        onClick={() => setOpen(true)}
      >
        {!small && <SlidersHorizontal />}
        {label}
      </Button>
      {open && <PolicyModal key={path} path={path} label={label} onClose={() => setOpen(false)} />}
    </>
  )
}

function PolicySection({
  title,
  tag,
  defaultOpen,
  children,
}: {
  title: string
  tag?: string
  defaultOpen?: boolean
  children: React.ReactNode
}) {
  const [open, setOpen] = useState(Boolean(defaultOpen))
  return (
    <Collapsible open={open} onOpenChange={setOpen} className="group/sec">
      <CollapsibleTrigger className="flex w-full cursor-pointer items-center justify-between rounded-lg border-0 bg-muted/50 px-3 py-2 text-left font-sans text-[0.8125rem] font-medium text-foreground outline-none hover:bg-muted">
        <span>{title}</span>
        <span className="flex items-center gap-2 text-xs text-muted-foreground">
          {tag && <span>{tag}</span>}
          <ChevronDown className="size-4 transition-transform duration-150 group-data-[open]/sec:rotate-180" />
        </span>
      </CollapsibleTrigger>
      <CollapsibleContent>
        <div className="divide-y divide-border/65 pt-2">{children}</div>
      </CollapsibleContent>
    </Collapsible>
  )
}

function PolicyModal({
  path,
  label,
  onClose,
}: {
  path: string
  label: string
  onClose: () => void
}) {
  const { can, cluster } = useAuth()
  const { t } = useUI()
  const writable = can('policies.write')
  const { data, error, isPending } = useAdmin<Policy>(path)
  const [edits, edit] = useState<Patch>({})
  const [rollback, undo] = useState<Patch | null>(null)
  const action = useAction()

  const source = {
    gateway: t('资源网关', 'Gateway'),
    default: t('默认策略', 'Default'),
    namespace: t('命名空间', 'Namespace'),
    identity: t('工作区', 'Identity'),
  }
  const basic: FieldSpec[] = [
    [
      'max_identity_concurrency',
      t('单工作区并发上限', 'Per-workspace concurrency'),
      t('0 为不限', '0 for unlimited'),
      4096,
    ],
    [
      'max_upload_bytes',
      t('单次上传上限', 'Upload limit'),
      t('字节，0 沿用部署值', 'Bytes, 0 inherits default'),
    ],
    [
      'max_stdout_bytes',
      t('输出截取上限', 'Captured output'),
      t('字节，0 沿用部署值', 'Bytes, 0 inherits default'),
      2147483647,
    ],
    [
      'max_timeout_seconds',
      t('执行超时 (秒)', 'Timeout (s)'),
      t('0 沿用部署值', '0 inherits default'),
      9223372036,
    ],
  ]
  const poolFields: FieldSpec[] = [
    ['isolation_mode', t('容器隔离模式', 'Isolation tier'), '', 2],
    ['container_runtime', t('容器运行时', 'OCI runtime'), '', 1],
    [
      'idle_ttl_seconds',
      t('独享空闲回收 (秒)', 'Idle TTL (s)'),
      t('0 沿用宿主机默认值', '0 inherits default'),
      86400,
    ],
  ]
  const sessionFields: FieldSpec[] = [
    ['max_session_idle_seconds', t('会话空闲超时 (秒)', 'Session idle (s)'), '', 9223372036],
    ['max_session_lifetime_seconds', t('会话总时长 (秒)', 'Session lifetime (s)'), '', 9223372036],
  ]
  const kernel: FieldSpec[] = [
    ['memory_high_bytes', t('内存回收阈值 (B)', 'Memory high'), ''],
    ['memory_max_bytes', t('内存上限 (B)', 'Memory limit'), ''],
    ['memory_swap_max_bytes', t('交换区上限 (B)', 'Swap limit'), ''],
    ['cpu_millis', t('CPU 配额 (毫核)', 'CPU millis'), '1000 = 1 Core', 2147483647],
    ['cpu_weight', t('CPU 权重', 'CPU weight'), '1–10000', 10000],
    ['pids_max', t('最大进程数', 'Max PIDs'), '', 2147483647],
  ]
  const network: FieldSpec[] = [
    ['network_mode', t('网络范围', 'Network access'), '', 3],
    ['network_ingress_bytes_per_second', t('下载限速 (B/s)', 'Ingress cap'), '', 10000000000],
    ['network_egress_bytes_per_second', t('上传限速 (B/s)', 'Egress cap'), '', 10000000000],
  ]

  const modes = [
    t('开放', 'Open'),
    t('禁网', 'Deny'),
    t('白名单', 'Allowlist'),
    t('仅公网', 'Public only'),
  ]
  const isolations = [
    t('共享热容器 (shared)', 'Warm shared'),
    t('独享容器 (dedicated)', 'Dedicated'),
    t('一次性容器 (ephemeral)', 'Ephemeral'),
  ]
  const runtimes = ['runc', 'gVisor (runsc)']

  function change(k: string, value: number | null) {
    const next = { ...edits }
    if (value === (data?.overrides[k] ?? null)) delete next[k]
    else next[k] = value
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
    toast.success(
      cluster
        ? t('已保存，等待节点确认。', 'Saved. Awaiting worker confirmation.')
        : t('策略已生效。', 'Policy applied.')
    )
    void invalidatePolicies()
    void refresh('nodes', 'audit')
  }

  const renderRow = ([key, fieldLabel, hint, max]: FieldSpec, unavailable = false) => {
    if (!data) return null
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
    const rawCurrent = (key in edits ? edits[key] : data.overrides[key]) ?? ''

    return (
      <div key={key} className="grid items-center gap-2.5 py-2.5 sm:grid-cols-[1fr_7.5rem_11rem]">
        <div>
          <label htmlFor={'policy-' + key} className="text-[0.84375rem] font-medium">
            {fieldLabel}
          </label>
          {hint && <div className="text-xs text-muted-foreground">{hint}</div>}
        </div>
        <div className="text-xs text-muted-foreground">
          <strong
            className="block text-foreground"
            title={value == null ? undefined : String(value)}
          >
            {display}
          </strong>
          <span>{source[data.sources[key]] ?? t('部署默认', 'Default')}</span>
        </div>
        {enumOptions ? (
          <Select
            id={'policy-' + key}
            aria-label={fieldLabel}
            disabled={!writable || unavailable || action.pending}
            value={rawCurrent === '' ? '__inherit__' : String(rawCurrent)}
            onValueChange={(val) => change(key, val === '__inherit__' ? null : Number(val))}
            options={[
              { value: '__inherit__', label: t('跟随上级', 'Inherit') },
              ...enumOptions.map((name, idx) => ({ value: String(idx), label: name })),
            ]}
          />
        ) : (
          <Input
            type="number"
            min={0}
            step={1}
            max={max ?? Number.MAX_SAFE_INTEGER}
            id={'policy-' + key}
            disabled={!writable || unavailable || action.pending}
            placeholder={t('跟随上级', 'Inherit')}
            value={rawCurrent}
            onChange={(e) => change(key, e.target.value === '' ? null : Number(e.target.value))}
          />
        )}
      </div>
    )
  }

  return (
    <FormDialog
      wide
      title={label}
      busy={action.pending}
      onClose={onClose}
      onSubmit={
        writable
          ? (e) => {
              e.preventDefault()
              void action.run(() => apply(edits))
            }
          : undefined
      }
      footer={
        writable ? (
          <div className="flex shrink-0 flex-wrap items-center justify-end gap-3 border-0 border-t border-solid border-border/70 bg-popover px-6 py-3.5">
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
        ) : null
      }
    >
      {!data ? (
        <Pending error={error} loading={isPending} />
      ) : (
        <>
          <div className="divide-y divide-border/65">{basic.map((f) => renderRow(f))}</div>

          <PolicySection
            title={t('容器池隔离', 'Container pool')}
            defaultOpen={poolFields.some(([k]) => k in data.overrides)}
          >
            {poolFields.map((f) => renderRow(f))}
          </PolicySection>

          <PolicySection
            title={t('持久化会话', 'Interpreter sessions')}
            defaultOpen={sessionFields.some(([k]) => k in data.overrides)}
          >
            {sessionFields.map((f) => renderRow(f))}
          </PolicySection>

          <PolicySection
            title={t('内核资源限制', 'Kernel limits')}
            tag={data.kernel_available ? 'cgroup v2' : t('不可用', 'Unavailable')}
            defaultOpen={kernel.some(([k]) => k in data.overrides)}
          >
            {kernel.map((f) => renderRow(f, !data.kernel_available))}
          </PolicySection>

          <PolicySection
            title={t('进程网络', 'Process network')}
            tag={data.network_available ? 'eBPF' : t('不可用', 'Unavailable')}
            defaultOpen={network.some(([k]) => k in data.overrides)}
          >
            {network.map((f) => renderRow(f, !data.network_available))}
          </PolicySection>
        </>
      )}
    </FormDialog>
  )
}

export function PolicyLookup() {
  const { t } = useUI()
  const { session } = useAuth()
  const [ns, setNS] = useState(session.namespaces?.[0] || '')
  const [hash, setHash] = useState('')
  const valid = /^[A-Za-z0-9_.-]{1,128}$/.test(ns) && ns !== '.' && ns !== '..'
  return (
    <section className="grid gap-4 rounded-2xl border border-solid border-border/85 bg-card p-5">
      <Field id="pl-ns" label={t('命名空间', 'Namespace')}>
        {session.namespaces?.length ? (
          <Select
            id="pl-ns"
            aria-label={t('命名空间', 'Namespace')}
            value={ns}
            onValueChange={setNS}
            options={session.namespaces.map((n) => ({ value: n, label: n }))}
          />
        ) : (
          <Input
            id="pl-ns"
            value={ns}
            onChange={(e) => setNS(e.target.value.trim())}
            maxLength={128}
          />
        )}
      </Field>
      {valid && (
        <div>
          <PolicyButton
            path={'namespaces/' + ns + '/policy'}
            label={t('命名空间策略', 'Namespace policy')}
          />
        </div>
      )}
      <Field id="pl-hash" label={t('工作区哈希', 'Workspace hash')}>
        <Input
          id="pl-hash"
          value={hash}
          maxLength={64}
          onChange={(e) => setHash(e.target.value.trim())}
        />
      </Field>
      {/^[0-9a-f]{64}$/.test(hash) && (
        <div>
          <PolicyButton
            path={'identities/' + hash + '/policy'}
            label={t('身份策略', 'Identity policy')}
          />
        </div>
      )}
    </section>
  )
}
