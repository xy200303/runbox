import { PolicyButton, PolicyLookup, invalidatePolicies } from './policy'
import { useState } from 'react'
import { Save, Undo2 } from 'lucide-react'
import { useAdmin, request, cache, refresh } from './api'
import { Confirm, Pending, Problem, Status, Title, useAction, useAuth, useUI } from './ui'
import { Button } from './components/ui/button'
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
  const [notice, saved] = useState('')
  const action = useAction()
  const writable = can('settings.write')
  const fields: [Key, string, string][] = [
    [
      'max_concurrency',
      t('节点并行上限', 'Node concurrency'),
      t('0 表示由调用方协调并行度。', 'Set 0 to let callers coordinate parallel work.'),
    ],
    [
      'max_identity_concurrency',
      t('单身份并行上限', 'Per-identity concurrency'),
      t('0 表示不增加身份限制。', 'Set 0 for no additional per-identity cap.'),
    ],
    [
      'max_queue',
      t('等待队列长度', 'Queue capacity'),
      t(
        '仅在超过显式设置的并行上限时使用。',
        'Used when a configured concurrency budget is reached.'
      ),
    ],
    [
      'min_free_bytes',
      t('最少可用字节', 'Minimum free bytes'),
      t('低于该值时暂停新分配。', 'Pause new allocations below this threshold.'),
    ],
    [
      'min_free_inodes',
      t('最少可用 inode', 'Minimum free inodes'),
      t(
        '按存储卷检查可用空间，不限制工作区文件数。',
        'Checks the volume without limiting workspace file counts.'
      ),
    ],
    [
      'retention_seconds',
      t('空闲工作区保留时间', 'Workspace retention'),
      t(
        '按秒设置。缩短保留时间前可查看受影响的工作区数量。',
        'Seconds. Preview affected workspaces before reducing retention.'
      ),
    ],
    [
      'sweep_interval_seconds',
      t('清理周期', 'Cleanup interval'),
      t('按秒设置。清理时跳过活跃工作区。', 'Seconds. Active workspaces are skipped.'),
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
    saved(
      cluster
        ? t('配置已保存，请查看节点应用状态。', 'Saved. Review rollout status below.')
        : t('配置已生效。', 'Settings applied.')
    )
    void invalidatePolicies()
    void refresh('nodes', 'audit')
  }
  return (
    <>
      <Title
        title={t('资源配置', 'Resource settings')}
        description={t(
          '修改后在线应用。留空继承部署值，已运行的操作继续执行。',
          'Changes apply live. Leave blank to inherit deployment values. Running operations continue.'
        )}
      >
        {!session.namespaces?.length && (can('monitor.read') || can('policies.write')) && (
          <PolicyButton label={t('默认策略', 'Default policy')} />
        )}
      </Title>
      {can('policies.write') && !can('monitor.read') && <PolicyLookup />}
      {can('settings.read') && <Pending loading={isPending} error={error} />}
      {data && (
        <form
          className="panel settings"
          onSubmit={(e) => {
            e.preventDefault()
            void action.run(() => submit(edits))
          }}
        >
          <h2>
            {t('资源准入', 'Resource gateway')}
            {!writable && <span className="muted">{t('只读', 'Read only')}</span>}
          </h2>
          {fields.map(([k, label, help]) => (
            <div className="setting" key={k}>
              <label htmlFor={k}>
                {label}
                <small>{help}</small>
              </label>
              <div className="effective">
                {t('生效值', 'Effective')} <b>{data.effective[k]}</b>
                <small>
                  {data.overrides[k] == null
                    ? t('来自部署', 'Deployment')
                    : t('来自管理端', 'Override')}
                </small>
              </div>
              <input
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
                placeholder={t('继承 ', 'Inherit ') + data.defaults[k]}
                id={k}
                disabled={!writable || action.pending}
                value={(k in edits ? edits[k] : data.overrides[k]) ?? ''}
                onChange={(e) => {
                  saved('')
                  edit({ ...edits, [k]: e.target.value === '' ? null : Number(e.target.value) })
                }}
              />
            </div>
          ))}
          <Problem error={action.error} />
          {writable && (
            <div className="actions p-5">
              {notice && (
                <span role="status" className="success me-auto">
                  {notice}
                </span>
              )}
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
          body={
            t(
              `按当前活动记录，保留 ${review.result.retention_seconds} 秒后有 ${review.result.eligible} 个工作区将符合清理条件，${review.result.active} 个活跃工作区将跳过。清理后无法恢复。`,
              `With ${review.result.retention_seconds} seconds of retention, ${review.result.eligible} workspaces currently qualify for deletion and ${review.result.active} active workspaces will be skipped. Deletion is permanent.`
            ) +
            (review.result.partial
              ? t(
                  ' 部分节点未回复，实际数量可能更多。',
                  ' Some nodes did not respond. Additional workspaces may qualify.'
                )
              : '')
          }
          action={() => apply(review.patch)}
          close={() => preview(null)}
        />
      )}
      {data && nodes.data && (
        <section className="panel mt-5">
          <h2>{t('节点应用状态', 'Rollout status')}</h2>
          {nodes.data.nodes.map((node) => {
            const diff = fields.filter(([key]) => node.applied?.[key] !== data.effective[key])
            return (
              <div key={node.node_id} className="setting">
                <strong>{node.endpoint}</strong>
                <span className="muted">
                  {!!(node.policy_failed || node.policy_pending) && (
                    <small>
                      {t('策略待确认', 'Pending policies')} {node.policy_pending} ·{' '}
                      {t('失败', 'Failed')} {node.policy_failed}
                    </small>
                  )}
                  {node.applied &&
                    diff
                      .map(
                        ([key, label]) =>
                          label + ' ' + node.applied![key] + ' → ' + data.effective[key]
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
        </section>
      )}
      <Problem error={nodes.error} />
    </>
  )
}
