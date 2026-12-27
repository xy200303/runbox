import { useState } from 'react'
import { Save, Undo2 } from 'lucide-react'
import { toast } from 'sonner'
import { PolicyButton, PolicyLookup, invalidatePolicies } from './policy'
import { useAdmin, request, cache, refresh } from './api'
import { Confirm, Pending, Problem, Status, useAction, useAuth, useUI } from './ui'
import { Button } from './components/ui/button'
import { Input } from './components/ui/input'
import type { Limits, Settings, Worker } from './types'

type CleanupPreview = {
  retention_seconds: number
  eligible: number
  active: number
  partial: boolean
}
type Key = keyof Limits
type Patch = Partial<Record<Key, number | null>>

export function SettingsPage() {
  const { t } = useUI()
  const { can, cluster, session } = useAuth()
  const { data, error, isPending } = useAdmin<Settings>('settings', can('settings.read'), 15000)
  const nodes = useAdmin<{ nodes: Worker[] }>('nodes', cluster && can('nodes.read'), 15000)
  const [edits, edit] = useState<Patch>({})
  const [rollback, undo] = useState<Patch | null>(null)
  const [review, preview] = useState<{ patch: Patch; result: CleanupPreview } | null>(null)
  const action = useAction()
  const writable = can('settings.write')
  const fields: [Key, string, string][] = [
    [
      'max_concurrency',
      t('节点并发上限', 'Node concurrency'),
      t(
        '这台节点同时可处理的请求数，填 0 不设上限。',
        'Concurrent requests on this node. Use 0 for unlimited.'
      ),
    ],
    [
      'max_identity_concurrency',
      t('单工作区并发上限', 'Per-workspace concurrency'),
      t(
        '单个工作区同时可处理的请求数，填 0 不设上限。',
        'Concurrent requests per workspace. Use 0 for unlimited.'
      ),
    ],
    [
      'max_queue',
      t('排队上限', 'Queue capacity'),
      t('达到并发上限时的最大排队数', 'Max queued requests when full'),
    ],
    [
      'min_free_bytes',
      t('最低剩余空间 (B)', 'Minimum free bytes'),
      t('低于该值暂停分配新工作区', 'Pause new workspaces below threshold'),
    ],
    [
      'min_free_inodes',
      t('至少保留的文件索引数（inode）', 'Minimum free file indexes (inodes)'),
      t(
        '磁盘创建文件或目录需要索引，低于此数会暂停分配新工作区。',
        'Files and directories need indexes. Below this level, new workspaces are paused.'
      ),
    ],
    [
      'retention_seconds',
      t('空闲保留时间 (秒)', 'Workspace retention (s)'),
      t('超时自动清理非活跃工作区', 'Auto-remove idle workspaces'),
    ],
    [
      'sweep_interval_seconds',
      t('清理扫描周期 (秒)', 'Cleanup interval (s)'),
      t('自动跳过运行中的工作区', 'Skips active workspaces'),
    ],
  ]

  async function submit(patch: Patch) {
    if (!data) return
    const seconds = patch.retention_seconds ?? data.defaults.retention_seconds
    if ('retention_seconds' in patch && seconds < data.effective.retention_seconds) {
      const result = await request<CleanupPreview>('settings/preview', 'POST', {
        retention_seconds: seconds,
      })
      preview({ patch, result })
      return
    }
    await apply(patch)
  }

  async function apply(patch: Patch) {
    if (!data) return
    const before: Patch = {}
    for (const k of Object.keys(patch) as Key[]) before[k] = data.overrides[k] ?? null
    const next = await request<Settings>('settings', 'PATCH', patch)
    cache.setQueryData(['settings'], next)
    edit({})
    undo(before)
    toast.success(cluster ? t('配置已保存。', 'Saved.') : t('配置已生效。', 'Settings applied.'))
    void invalidatePolicies()
    void refresh('nodes', 'audit')
  }

  return (
    <div className="grid min-w-0 grid-cols-1 gap-4">
      <div className="text-sm text-muted-foreground">
        {t(
          '这里的设置对整个节点生效。工作区的超时、上传大小等限制可以在默认策略或工作区策略中调整。',
          'These limits apply to the whole node. Set timeouts and upload sizes in the default or workspace policy.'
        )}
      </div>
      {can('policies.write') && !can('monitor.read') && <PolicyLookup />}
      {can('settings.read') && <Pending loading={isPending} error={error} />}

      {data && (
        <form
          className="rounded-2xl border border-solid border-border/85 bg-card shadow-[0_1px_3px_rgb(15_23_42/0.03),0_1px_2px_rgb(15_23_42/0.02)]"
          onSubmit={(e) => {
            e.preventDefault()
            void action.run(() => submit(edits))
          }}
        >
          <div className="flex flex-wrap items-center justify-between gap-3 border-0 border-b border-solid border-border/75 px-5 py-4">
            <div className="flex items-center gap-2.5">
              <h1 className="m-0 text-lg font-semibold tracking-tight">
                {t('资源配置', 'Resource settings')}
              </h1>
              {!writable && (
                <span className="rounded-md bg-muted px-2 py-0.5 text-xs text-muted-foreground">
                  {t('只读', 'Read only')}
                </span>
              )}
            </div>
            {!session.namespaces?.length && (can('monitor.read') || can('policies.write')) && (
              <PolicyButton label={t('默认策略', 'Default policy')} />
            )}
          </div>

          <div className="divide-y divide-border/75">
            {fields.map(([k, label, help]) => {
              const overridden = data.overrides[k] != null
              return (
                <div
                  key={k}
                  className="grid items-center gap-3 px-5 py-3.5 sm:grid-cols-[1fr_9rem_12rem]"
                >
                  <div>
                    <label htmlFor={k} className="text-sm font-medium text-foreground">
                      {label}
                    </label>
                    <div className="mt-0.5 text-xs text-muted-foreground">{help}</div>
                  </div>
                  <div className="text-xs text-muted-foreground">
                    <span>{t('当前', 'Current')} </span>
                    <strong className="font-mono text-foreground">{data.effective[k]}</strong>
                    <div className={overridden ? 'text-primary' : ''}>
                      {overridden ? t('已覆盖', 'Override') : t('部署默认', 'Default')}
                    </div>
                  </div>
                  <Input
                    type="number"
                    min={k.endsWith('_seconds') ? 1 : 0}
                    step={1}
                    max={
                      k.startsWith('max_')
                        ? 4096
                        : k.endsWith('_seconds')
                          ? 9223372036
                          : Number.MAX_SAFE_INTEGER
                    }
                    placeholder={t('默认 ', 'Default ') + data.defaults[k]}
                    id={k}
                    disabled={!writable || action.pending}
                    value={(k in edits ? edits[k] : data.overrides[k]) ?? ''}
                    onChange={(e) => {
                      edit({
                        ...edits,
                        [k]: e.target.value === '' ? null : Number(e.target.value),
                      })
                    }}
                  />
                </div>
              )
            })}
          </div>

          {writable && (
            <div className="flex flex-wrap items-center justify-end gap-3 border-0 border-t border-solid border-border/75 px-5 py-3.5">
              {rollback && (
                <Button
                  type="button"
                  variant="outline"
                  disabled={action.pending}
                  onClick={() => void action.run(() => submit(rollback))}
                >
                  <Undo2 />
                  {t('恢复上次配置', 'Restore previous')}
                </Button>
              )}
              <Button type="submit" disabled={action.pending || !Object.keys(edits).length}>
                <Save />
                {t('保存更改', 'Save changes')}
              </Button>
            </div>
          )}
        </form>
      )}

      {review && (
        <Confirm
          title={t('缩短保留时间', 'Reduce retention')}
          body={t(
            `保留 ${review.result.retention_seconds} 秒后，${review.result.eligible} 个空闲工作区将被清理，${review.result.active} 个活跃工作区保留。`,
            `${review.result.eligible} idle workspaces will be deleted; ${review.result.active} active workspaces skipped.`
          )}
          action={() => apply(review.patch)}
          close={() => preview(null)}
        />
      )}

      {data && nodes.data && (
        <section className="rounded-2xl border border-solid border-border/85 bg-card shadow-[0_1px_3px_rgb(15_23_42/0.03)]">
          <div className="border-0 border-b border-solid border-border/75 px-5 py-3.5">
            <h2 className="m-0 text-base font-semibold">{t('节点同步状态', 'Rollout status')}</h2>
          </div>
          <div className="divide-y divide-border/75">
            {nodes.data.nodes.map((node) => {
              const diff = fields.filter(([key]) => node.applied?.[key] !== data.effective[key])
              return (
                <div
                  key={node.node_id}
                  className="flex flex-wrap items-center justify-between gap-3 px-5 py-3 text-sm"
                >
                  <strong>{node.endpoint}</strong>
                  <span className="text-xs text-muted-foreground">
                    {node.applied &&
                      diff
                        .map(
                          ([key, label]) =>
                            `${label} ${node.applied![key]} → ${data.effective[key]}`
                        )
                        .join(' · ')}
                  </span>
                  <Status
                    value={
                      node.policy_failed
                        ? 'failed'
                        : !node.applied
                          ? node.status
                          : diff.length || node.policy_pending
                            ? 'updating'
                            : 'applied'
                    }
                  />
                </div>
              )
            })}
          </div>
        </section>
      )}
      <Problem error={nodes.error} />
    </div>
  )
}
