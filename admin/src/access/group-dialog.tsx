import { useState } from 'react'
import { ChevronDown } from 'lucide-react'
import { toast } from 'sonner'
import type { Group, GroupNetworkMode, TokenRoleName } from '../types'
import { request } from '../api'
import { Field, FormDialog } from '../components/modals'
import { Checkbox } from '../components/ui/checkbox'
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from '../components/ui/collapsible'
import { Input } from '../components/ui/input'
import { Select } from '../components/ui/select'
import { useUI, useAction } from '../ui'
import { groupForm, type GroupFormValues, type Issued } from './forms'

export function GroupDialog({
  initial,
  canIssueToken,
  onSaved,
  close,
}: {
  initial?: Group
  canIssueToken: boolean
  onSaved: (issued?: Issued) => void
  close: () => void
}) {
  const { t } = useUI()
  const { pending, run } = useAction()
  const editing = Boolean(initial)
  const isDefault = initial?.name === 'default'
  const [advancedOpen, setAdvancedOpen] = useState(
    Boolean(
      initial?.cpus ||
      initial?.memory_mb ||
      initial?.idle_ttl_seconds ||
      initial?.retention_seconds ||
      initial?.runtime
    )
  )
  const [form, setForm] = useState(() => groupForm(initial, canIssueToken))
  function patchForm(next: Partial<GroupFormValues>) {
    setForm((prev) => ({ ...prev, ...next }))
  }

  return (
    <FormDialog
      wide
      title={
        editing
          ? t(`编辑分组 · ${initial?.name}`, `Edit Group · ${initial?.name}`)
          : t('新建业务分组', 'New Group')
      }
      busy={pending}
      disabled={!editing && !form.name.trim()}
      submitLabel={
        editing
          ? t('保存', 'Save')
          : form.issueToken
            ? t('创建分组并签发令牌', 'Create group & token')
            : t('创建分组', 'Create group')
      }
      onClose={close}
      onSubmit={(e) => {
        e.preventDefault()
        void run(async () => {
          const groupName = editing ? initial!.name : form.name.trim()
          const payload = {
            ...(editing ? {} : { name: groupName, isolated: true }),
            description: form.description.trim(),
            ...(isDefault ? {} : { workspace_dir: form.workspace_dir.trim() }),
            isolation: form.isolation,
            image: form.image.trim(),
            network_mode: form.network_mode,
            network_none: form.network_mode === 'none',
            cpus: form.cpus.trim() ? Number(form.cpus) : 0,
            memory_mb: form.memory_mb.trim() ? Number(form.memory_mb) : 0,
            pids: form.pids.trim() ? Number(form.pids) : 0,
            runtime: form.runtime,
            idle_ttl_seconds: form.idle_ttl_seconds.trim() ? Number(form.idle_ttl_seconds) : 0,
            retention_seconds: form.retention_seconds.trim() ? Number(form.retention_seconds) : 0,
          }
          if (editing) {
            await request('groups/' + encodeURIComponent(groupName), 'PATCH', payload)
            toast.success(t('分组配置已保存', 'Group updated'))
            onSaved()
            return
          }
          await request<Group>('groups', 'POST', payload)
          if (form.issueToken && canIssueToken) {
            const issued = await request<Issued>('tokens', 'POST', {
              role: form.tokenRole,
              groups: [groupName],
              label: form.description.trim() || groupName,
            })
            toast.success(t('分组与访问令牌已创建', 'Group & token created'))
            onSaved(issued)
          } else {
            toast.success(t('业务分组已创建', 'Group created'))
            onSaved()
          }
        })
      }}
    >
      {!editing && (
        <div className="grid gap-3.5 sm:grid-cols-2">
          <Field id="group-name" label={t('分组名称', 'Group name')}>
            <Input
              id="group-name"
              required
              pattern="[A-Za-z0-9._-]{1,64}"
              value={form.name}
              placeholder={t('例如 uni-agent、crm', 'e.g. uni-agent, crm')}
              onChange={(e) => patchForm({ name: e.target.value })}
            />
          </Field>
          <Field id="group-desc" label={t('用途备注（可选）', 'Note (optional)')}>
            <Input
              id="group-desc"
              value={form.description}
              placeholder={t('例如 通用智能体生产环境', 'e.g. Agent production')}
              onChange={(e) => patchForm({ description: e.target.value })}
            />
          </Field>
        </div>
      )}

      {editing && (
        <Field id="group-desc" label={t('用途备注（可选）', 'Note (optional)')}>
          <Input
            id="group-desc"
            value={form.description}
            placeholder={t('输入分组备注', 'Group note')}
            onChange={(e) => patchForm({ description: e.target.value })}
          />
        </Field>
      )}

      <div className="grid gap-3.5 sm:grid-cols-2">
        <Field id="group-image" label={t('容器镜像', 'Container image')}>
          <Select
            id="group-image"
            aria-label={t('容器镜像', 'Container image')}
            value={['', 'full', 'toolbox', 'minimal'].includes(form.image) ? form.image : ''}
            onValueChange={(val) => patchForm({ image: val })}
            options={[
              { value: '', label: t('跟随默认镜像', 'Host default') },
              { value: 'full', label: 'full' },
              { value: 'toolbox', label: 'toolbox' },
              { value: 'minimal', label: 'minimal' },
            ]}
          />
        </Field>
        <Field id="group-net" label={t('出网策略', 'Network egress')}>
          <Select
            id="group-net"
            aria-label={t('出网策略', 'Network egress')}
            value={form.network_mode}
            onValueChange={(val) => patchForm({ network_mode: val as GroupNetworkMode })}
            options={[
              {
                value: 'public_only',
                label: t('仅公网（拦截内网与云元数据）', 'Public only (block RFC1918 & metadata)'),
              },
              { value: 'none', label: t('完全禁网 (--network=none)', 'Disabled (none)') },
              { value: 'full', label: t('全部放行（含内网）', 'Unrestricted (full)') },
            ]}
          />
        </Field>
      </div>

      <div className="grid gap-3.5 sm:grid-cols-2">
        <Field id="group-tier" label={t('默认容器形态', 'Default tier')}>
          <Select
            id="group-tier"
            aria-label={t('默认容器形态', 'Default tier')}
            value={form.isolation}
            onValueChange={(val) => patchForm({ isolation: val as GroupFormValues['isolation'] })}
            options={[
              { value: 'shared', label: t('组内共享热容器 (shared)', 'Group shared (shared)') },
              {
                value: 'dedicated',
                label: t('按会话独享容器 (dedicated)', 'Dedicated (dedicated)'),
              },
              { value: 'ephemeral', label: t('一次性容器 (ephemeral)', 'Ephemeral (ephemeral)') },
            ]}
          />
        </Field>
        {!isDefault && (
          <Field id="group-dir" label={t('工作目录（可选）', 'Workspace path (optional)')}>
            <Input
              id="group-dir"
              value={form.workspace_dir}
              placeholder={t('留空使用 groups/<名称>', 'Default groups/<name>')}
              onChange={(e) => patchForm({ workspace_dir: e.target.value })}
            />
          </Field>
        )}
      </div>

      <Collapsible open={advancedOpen} onOpenChange={setAdvancedOpen} className="group/adv">
        <CollapsibleTrigger className="flex w-full cursor-pointer items-center justify-between rounded-lg border-0 bg-muted/50 px-3 py-2 text-left font-sans text-[0.8125rem] font-medium text-foreground outline-none hover:bg-muted">
          <span>{t('资源配额与回收周期', 'Quotas & lifecycle')}</span>
          <ChevronDown className="size-4 text-muted-foreground transition-transform duration-150 group-data-[open]/adv:rotate-180" />
        </CollapsibleTrigger>
        <CollapsibleContent>
          <div className="grid gap-3.5 pt-3.5 sm:grid-cols-2">
            <Field id="group-cpus" label={t('CPU 核数', 'CPUs')}>
              <Input
                id="group-cpus"
                type="number"
                min="0"
                max="256"
                step="0.5"
                value={form.cpus}
                placeholder="2"
                onChange={(e) => patchForm({ cpus: e.target.value })}
              />
            </Field>
            <Field id="group-mem" label={t('内存上限 (MiB)', 'Memory (MiB)')}>
              <Input
                id="group-mem"
                type="number"
                min="64"
                step="128"
                value={form.memory_mb}
                placeholder="2048"
                onChange={(e) => patchForm({ memory_mb: e.target.value })}
              />
            </Field>
            <Field id="group-idle" label={t('空闲容器回收秒数', 'Idle TTL (s)')}>
              <Input
                id="group-idle"
                type="number"
                min="0"
                value={form.idle_ttl_seconds}
                placeholder="0"
                onChange={(e) => patchForm({ idle_ttl_seconds: e.target.value })}
              />
            </Field>
            <Field id="group-ret" label={t('工作区文件保留秒数', 'Retention (s)')}>
              <Input
                id="group-ret"
                type="number"
                min="0"
                value={form.retention_seconds}
                placeholder={t('继承全局设置', 'Inherit default')}
                onChange={(e) => patchForm({ retention_seconds: e.target.value })}
              />
            </Field>
            <Field id="group-rt" label={t('容器运行时', 'OCI runtime')}>
              <Select
                id="group-rt"
                aria-label={t('容器运行时', 'OCI runtime')}
                value={form.runtime}
                onValueChange={(val) => patchForm({ runtime: val as GroupFormValues['runtime'] })}
                options={[
                  { value: '', label: t('自动选择', 'Auto') },
                  { value: 'runc', label: 'runc' },
                  { value: 'runsc', label: 'gVisor (runsc)' },
                ]}
              />
            </Field>
          </div>
        </CollapsibleContent>
      </Collapsible>

      {!editing && canIssueToken && (
        <div className="grid gap-2.5 rounded-xl border border-solid border-border/80 bg-muted/35 p-3">
          <label className="flex cursor-pointer items-center gap-2 text-sm font-medium text-foreground">
            <Checkbox
              checked={form.issueToken}
              onCheckedChange={(val) => patchForm({ issueToken: val === true })}
            />
            <span>
              {t('同时签发该分组的访问令牌', 'Also issue an access token for this group')}
            </span>
          </label>
          {form.issueToken && (
            <Select
              aria-label={t('初始令牌角色', 'Initial token role')}
              value={form.tokenRole}
              onValueChange={(val) => patchForm({ tokenRole: val as TokenRoleName })}
              options={[
                {
                  value: 'group_admin',
                  label: t(
                    '分组管理员（业务接口 + 本组后台）',
                    'Group Admin (API + Admin for this group)'
                  ),
                },
                {
                  value: 'group_runner',
                  label: t('仅接口调用（最小权限生产后端）', 'Group Runner (API only)'),
                },
                {
                  value: 'group_viewer',
                  label: t('只读观察员（仅查看本组后台）', 'Group Viewer (Read-only Admin access)'),
                },
              ]}
            />
          )}
        </div>
      )}
    </FormDialog>
  )
}
