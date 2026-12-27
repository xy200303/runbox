import { useMemo, useState } from 'react'
import { toast } from 'sonner'
import type { Group, Token, TokenRoleName } from '../types'
import { request } from '../api'
import { Field, FormDialog } from '../components/modals'
import { Checkbox } from '../components/ui/checkbox'
import { Input } from '../components/ui/input'
import { Select } from '../components/ui/select'
import { useUI, useAction, short } from '../ui'
import { grantGroups, grantPayload, type Issued } from './forms'

export function TokenGrantDialog({
  initial,
  defaultGroup,
  groups,
  isSuperadmin,
  onSaved,
  close,
}: {
  initial?: Token
  defaultGroup?: string
  groups: Group[]
  isSuperadmin: boolean
  onSaved: (issued?: Issued) => void
  close: () => void
}) {
  const { t } = useUI()
  const { pending, run } = useAction()
  const editing = Boolean(initial)
  const groupNames = useMemo(
    () => (groups.length > 0 ? groups.map((g) => g.name) : ['default']),
    [groups]
  )
  const [label, setLabel] = useState(initial?.label || '')
  const [role, setRole] = useState<TokenRoleName>(() => {
    const r = initial?.role
    if (r === 'superadmin' || r === 'group_admin' || r === 'group_runner' || r === 'group_viewer') {
      return r
    }
    return 'group_admin'
  })
  const [selectedGroups, setSelectedGroups] = useState(() =>
    grantGroups(initial, defaultGroup, groupNames)
  )
  const roleOptions = useMemo(() => {
    const opts = [
      {
        value: 'group_admin',
        label: t('分组管理员（业务接口 + 本组后台）', 'Group Admin (API + Admin for this group)'),
      },
      {
        value: 'group_runner',
        label: t('仅接口调用（最小权限生产后端）', 'Group Runner (API only)'),
      },
      {
        value: 'group_viewer',
        label: t('只读观察员（仅查看本组后台）', 'Group Viewer (Read-only Admin access)'),
      },
    ]
    if (isSuperadmin) {
      opts.push({
        value: 'superadmin',
        label: t('超级管理员（全部分组与系统设置）', 'Superadmin (All groups & system)'),
      })
    }
    return opts
  }, [isSuperadmin, t])

  const toggleGroup = (name: string, checked: boolean) => {
    setSelectedGroups((prev) =>
      checked ? [...new Set([...prev, name])] : prev.filter((item) => item !== name)
    )
  }

  return (
    <FormDialog
      title={
        editing
          ? t(
              `编辑令牌权限 · ${initial?.token_preview || short(initial?.id || '')}`,
              `Edit Token · ${initial?.token_preview || short(initial?.id || '')}`
            )
          : t('签发访问令牌', 'Issue Access Token')
      }
      busy={pending}
      disabled={role !== 'superadmin' && selectedGroups.length === 0}
      submitLabel={editing ? t('保存权限', 'Save') : t('签发令牌', 'Issue token')}
      onClose={close}
      onSubmit={(e) => {
        e.preventDefault()
        void run(async () => {
          const payload = grantPayload(label, role, selectedGroups)
          if (editing && initial) {
            await request('tokens/' + encodeURIComponent(initial.id), 'PATCH', payload)
            toast.success(t('令牌权限已更新，立即生效', 'Token permissions updated'))
            onSaved()
          } else {
            const out = await request<Issued>('tokens', 'POST', payload)
            toast.success(t('访问令牌已签发', 'Access token issued'))
            onSaved(out)
          }
        })
      }}
    >
      <Field id="token-label" label={t('令牌备注（可选）', 'Label (optional)')}>
        <Input
          id="token-label"
          value={label}
          placeholder={t('例如 CRM 生产后端、运维值班', 'e.g. CRM backend')}
          onChange={(e) => setLabel(e.target.value)}
        />
      </Field>

      <Field id="token-role" label={t('权限角色', 'Role')}>
        <Select
          id="token-role"
          aria-label={t('权限角色', 'Role')}
          value={role}
          onValueChange={(val) => setRole(val as TokenRoleName)}
          options={roleOptions}
        />
      </Field>

      {role !== 'superadmin' && (
        <div className="grid gap-2">
          <span className="text-[0.8125rem] font-medium text-foreground">
            {t('授权业务分组（可多选，组内多租户 Namespace 不受限）', 'Authorized groups')}
          </span>
          <div className="grid max-h-44 grid-cols-2 gap-2 overflow-y-auto rounded-xl border border-solid border-border/80 bg-muted/30 p-3">
            {groupNames.map((name) => (
              <label
                key={name}
                className="flex cursor-pointer items-center gap-2 text-sm text-foreground"
              >
                <Checkbox
                  checked={selectedGroups.includes(name)}
                  onCheckedChange={(val) => toggleGroup(name, val === true)}
                />
                <code className="truncate text-[0.8125rem]">{name}</code>
              </label>
            ))}
          </div>
        </div>
      )}
    </FormDialog>
  )
}
