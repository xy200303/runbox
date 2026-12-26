import { useEffect, useMemo, useState } from 'react'
import { ChevronDown, Plus } from 'lucide-react'
import { toast } from 'sonner'
import type { ColumnDef } from '@tanstack/react-table'
import type { Audit, Group, GroupNetworkMode, Token, TokenRoleName } from './types'
import { useAdmin, request, refresh } from './api'
import { DataTable, RecordDetails, RecordId } from './components/data-table'
import { Field, FormDialog } from './components/modals'
import { Button } from './components/ui/button'
import { Checkbox } from './components/ui/checkbox'
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from './components/ui/collapsible'
import { Input } from './components/ui/input'
import { Select } from './components/ui/select'
import { Tabs, TabsContent, TabsList, TabsTrigger } from './components/ui/tabs'
import {
  CopyButton,
  Status,
  Confirm,
  useUI,
  useAuth,
  useGroupScope,
  useAction,
  date,
  bytes,
  short,
} from './ui'

type Issued = Token & { token: string }

interface GroupFormValues {
  name: string
  description: string
  workspace_dir: string
  isolation: 'shared' | 'dedicated' | 'ephemeral'
  image: string
  network_mode: GroupNetworkMode
  cpus: string
  memory_mb: string
  pids: string
  runtime: '' | 'runc' | 'runsc'
  idle_ttl_seconds: string
  retention_seconds: string
  issueToken: boolean
  tokenRole: TokenRoleName
}

function GroupDialog({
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
  const [form, setForm] = useState<GroupFormValues>(() => ({
    name: initial?.name || '',
    description: initial?.description || '',
    workspace_dir: initial?.workspace_dir || '',
    isolation: initial?.isolation || 'shared',
    image: initial?.image || '',
    network_mode: initial?.network_mode || (initial?.network_none ? 'none' : 'public_only'),
    cpus: initial?.cpus ? String(initial.cpus) : '',
    memory_mb: initial?.memory_mb ? String(initial.memory_mb) : '',
    pids: initial?.pids ? String(initial.pids) : '',
    runtime: initial?.runtime || '',
    idle_ttl_seconds: initial?.idle_ttl_seconds ? String(initial.idle_ttl_seconds) : '',
    retention_seconds: initial?.retention_seconds ? String(initial.retention_seconds) : '',
    issueToken: !editing && canIssueToken,
    tokenRole: 'group_admin',
  }))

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
                    'Group Admin (API + group console)'
                  ),
                },
                {
                  value: 'group_runner',
                  label: t('仅接口调用（最小权限生产后端）', 'Group Runner (API only)'),
                },
                {
                  value: 'group_viewer',
                  label: t('只读观察员（仅查看本组后台）', 'Group Viewer (Read-only console)'),
                },
              ]}
            />
          )}
        </div>
      )}
    </FormDialog>
  )
}

function TokenGrantDialog({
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
  const [selectedGroups, setSelectedGroups] = useState<string[]>(() => {
    if (initial?.groups?.length && !initial.groups.includes('*')) {
      return initial.groups
    }
    if (initial?.name && initial.name !== 'default') {
      return [initial.name]
    }
    if (defaultGroup && groupNames.includes(defaultGroup)) {
      return [defaultGroup]
    }
    return [groupNames[0] || 'default']
  })

  const roleOptions = useMemo(() => {
    const opts = [
      {
        value: 'group_admin',
        label: t('分组管理员（业务接口 + 本组后台）', 'Group Admin (API + group console)'),
      },
      {
        value: 'group_runner',
        label: t('仅接口调用（最小权限生产后端）', 'Group Runner (API only)'),
      },
      {
        value: 'group_viewer',
        label: t('只读观察员（仅查看本组后台）', 'Group Viewer (Read-only console)'),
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
          const payload = {
            label: label.trim(),
            role,
            groups: role === 'superadmin' ? ['*'] : selectedGroups,
          }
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

function RotateTokenDialog({
  token,
  onRotated,
  close,
}: {
  token: Token
  onRotated: (issued: Issued) => void
  close: () => void
}) {
  const { t } = useUI()
  const { pending, run } = useAction()
  const [grace, setGrace] = useState('3600')

  return (
    <FormDialog
      title={t('平滑轮换访问令牌', 'Rotate Access Token')}
      description={
        (token.label ? `${token.label} · ` : '') + (token.token_preview || short(token.id))
      }
      busy={pending}
      submitLabel={t('生成新令牌', 'Rotate token')}
      onClose={close}
      onSubmit={(e) => {
        e.preventDefault()
        void run(async () => {
          const graceSeconds = Number(grace) || 0
          const out = await request<Issued>(
            'tokens/' + encodeURIComponent(token.id) + '/rotate',
            'POST',
            graceSeconds > 0 ? { grace_seconds: graceSeconds } : undefined
          )
          toast.success(
            graceSeconds > 0
              ? t('新令牌已生成，旧令牌进入宽限期', 'Rotated with grace period')
              : t('令牌已轮换，旧令牌已作废', 'Token rotated')
          )
          onRotated(out)
        })
      }}
    >
      <Field id="rotate-grace" label={t('旧令牌宽限期', 'Old token grace period')}>
        <Select
          id="rotate-grace"
          aria-label={t('旧令牌宽限期', 'Old token grace period')}
          value={grace}
          onValueChange={setGrace}
          options={[
            { value: '3600', label: t('保留 1 小时（零停机推荐）', '1 hour grace (Recommended)') },
            { value: '21600', label: t('保留 6 小时', '6 hours grace') },
            { value: '86400', label: t('保留 24 小时', '24 hours grace') },
            { value: '0', label: t('立即作废旧令牌', 'Expire immediately (0s)') },
          ]}
        />
      </Field>
    </FormDialog>
  )
}

function tokenState(x: Token): 'active' | 'grace' | 'revoked' | 'expired' {
  const now = Date.now()
  if (x.expires_at && Date.parse(x.expires_at) <= now) return 'expired'
  if (x.revoked_at) {
    if (x.grace_until && Date.parse(x.grace_until) > now) return 'grace'
    return 'revoked'
  }
  return 'active'
}

function roleLabel(x: Token, t: (z: string, e: string) => string) {
  if (x.is_master || x.role === 'superadmin') return t('超级管理员', 'Superadmin')
  switch (x.role) {
    case 'group_admin':
      return t('分组管理员', 'Group Admin')
    case 'group_runner':
      return t('仅接口调用', 'Group Runner')
    case 'group_viewer':
      return t('只读观察员', 'Group Viewer')
    default:
      return x.purpose === 'admin' ? t('管理权限', 'Admin') : t('业务接口', 'Business')
  }
}

function networkLabel(
  mode: GroupNetworkMode | undefined,
  netNone: boolean | undefined,
  t: (z: string, e: string) => string
) {
  const eff = mode || (netNone ? 'none' : 'public_only')
  switch (eff) {
    case 'none':
      return t('禁网', 'Disabled')
    case 'full':
      return t('全部放行', 'Full')
    default:
      return t('仅公网', 'Public only')
  }
}

export function Access({ hash = '' }: { hash?: string }) {
  const { t } = useUI()
  const { session, can, isSuperadmin } = useAuth()
  const { group: selectedGroup, groups: cachedGroups } = useGroupScope()

  const canGroups = can('groups.read')
  const canTokens = can('tokens.read')
  const canAudit = can('audit.read')

  const defaultTab =
    hash === '#audit' && canAudit
      ? 'audit'
      : hash === '#tokens' && canTokens
        ? 'tokens'
        : canGroups
          ? 'groups'
          : canTokens
            ? 'tokens'
            : 'audit'

  const [tab, setTab] = useState<string>(defaultTab)
  useEffect(() => {
    if (hash === '#audit' && canAudit) setTab('audit')
    else if (hash === '#tokens' && canTokens) setTab('tokens')
    else if (hash === '#groups' && canGroups) setTab('groups')
  }, [canAudit, canGroups, canTokens, hash])

  const groupsQuery = useAdmin<{ groups: Group[] }>('groups', canGroups, 20000)
  const tokens = useAdmin<{ tokens: Token[] }>('tokens', tab === 'tokens' && canTokens, 20000)
  const auditPath = selectedGroup ? 'audit?group=' + encodeURIComponent(selectedGroup) : 'audit'
  const events = useAdmin<{ events: Audit[] }>(auditPath, tab === 'audit' && canAudit, 15000)

  const [search, setSearch] = useState('')
  const [creatingGroup, setCreatingGroup] = useState(false)
  const [editingGroup, setEditingGroup] = useState<Group | null>(null)
  const [deletingGroup, setDeletingGroup] = useState<Group | null>(null)

  const [creatingTokenForGroup, setCreatingTokenForGroup] = useState<string | null>(null)
  const [editingToken, setEditingToken] = useState<Token | null>(null)
  const [rotatingToken, setRotatingToken] = useState<Token | null>(null)
  const [revokingToken, setRevokingToken] = useState<Token | null>(null)
  const [secret, saveSecret] = useState<Issued | null>(null)

  const allGroups = groupsQuery.data?.groups ?? cachedGroups
  const keyword = search.trim().toLowerCase()

  const groupRows = useMemo(
    () =>
      allGroups.filter(
        (g) =>
          (!selectedGroup || g.name === selectedGroup) &&
          (!keyword ||
            [g.name, g.description ?? '', g.workspace_dir ?? '', g.image ?? ''].some((s) =>
              s.toLowerCase().includes(keyword)
            ))
      ),
    [allGroups, keyword, selectedGroup]
  )

  const tokenRows = useMemo(
    () =>
      (tokens.data?.tokens ?? []).filter((x) => {
        if (selectedGroup) {
          const eff = x.groups?.length ? x.groups : x.name ? [x.name] : ['default']
          if (!eff.includes('*') && !eff.includes(selectedGroup)) return false
        }
        return !keyword || JSON.stringify(Object.values(x)).toLowerCase().includes(keyword)
      }),
    [keyword, selectedGroup, tokens.data?.tokens]
  )

  const auditRows = useMemo(
    () =>
      (events.data?.events ?? []).filter(
        (x) => !keyword || JSON.stringify(Object.values(x)).toLowerCase().includes(keyword)
      ),
    [events.data?.events, keyword]
  )

  const groupColumns = useMemo<ColumnDef<Group>[]>(
    () => [
      {
        header: t('分组名称', 'Group'),
        accessorKey: 'name',
        size: 185,
        cell: ({ row: { original: g } }) => (
          <div className="min-w-0">
            <div className="flex items-center gap-1.5">
              <strong className="font-medium">{g.name}</strong>
              {g.built_in && (
                <span className="rounded-md bg-muted px-1.5 py-0.5 text-[0.7rem] text-muted-foreground">
                  {t('默认', 'Built-in')}
                </span>
              )}
            </div>
            {g.description && (
              <div className="mt-0.5 truncate text-xs text-muted-foreground">{g.description}</div>
            )}
          </div>
        ),
      },
      {
        header: t('工作目录', 'Workspace'),
        accessorKey: 'workspace_dir',
        size: 220,
        cell: ({ row: { original: g } }) => (
          <code>
            {g.workspace_dir ||
              (g.name === 'default'
                ? '<RUNBOX_ROOT>/workspaces'
                : `<RUNBOX_ROOT>/groups/${g.name}`)}
          </code>
        ),
      },
      {
        header: t('容器配置', 'Container'),
        id: 'container',
        size: 195,
        cell: ({ row: { original: g } }) => {
          const tier =
            g.isolation === 'dedicated'
              ? t('独享容器', 'Dedicated')
              : g.isolation === 'ephemeral'
                ? t('一次性容器', 'Ephemeral')
                : t('组内共享', 'Shared')
          const parts = [tier]
          if (g.image) parts.push(g.image)
          parts.push(
            `${g.cpus || 2}C / ${g.memory_mb ? bytes(g.memory_mb * 1024 * 1024) : '2 GiB'}`
          )
          if (g.runtime === 'runsc') parts.push('gVisor')
          return parts.join(' · ')
        },
      },
      {
        header: t('出网策略', 'Network'),
        accessorKey: 'network_mode',
        size: 120,
        cell: ({ row: { original: g } }) => networkLabel(g.network_mode, g.network_none, t),
      },
      {
        header: t('工作区 / 令牌', 'Usage'),
        id: 'usage',
        size: 145,
        cell: ({ row: { original: g } }) => (
          <span className="text-[0.8125rem] tabular-nums text-muted-foreground">
            {g.total_identities ?? 0} {t('工作区', 'ws')} · {g.active_tokens ?? 0}{' '}
            {t('令牌', 'tok')}
          </span>
        ),
      },
      {
        header: t('操作', 'Actions'),
        id: 'actions',
        size: 180,
        enableHiding: false,
        cell: ({ row: { original: g } }) => (
          <div className="flex flex-wrap items-center gap-3">
            {can('tokens.write') && (
              <Button variant="link" size="link" onClick={() => setCreatingTokenForGroup(g.name)}>
                {t('签发令牌', 'Issue token')}
              </Button>
            )}
            {can('groups.write') && (
              <Button variant="link" size="link" onClick={() => setEditingGroup(g)}>
                {t('配置', 'Edit')}
              </Button>
            )}
            {can('groups.write') && !g.built_in && g.name !== 'default' && (
              <Button
                variant="link"
                size="link"
                className="text-destructive"
                onClick={() => setDeletingGroup(g)}
              >
                {t('删除', 'Delete')}
              </Button>
            )}
            {!can('tokens.write') && !can('groups.write') && '—'}
          </div>
        ),
      },
    ],
    [can, t]
  )

  const tokenColumns = useMemo<ColumnDef<Token>[]>(
    () => [
      {
        header: t('令牌指纹', 'Token'),
        accessorKey: 'token_preview',
        size: 195,
        cell: ({ row: { original: x } }) => (
          <div className="min-w-0">
            <code className="font-mono text-[0.8125rem] font-medium text-foreground">
              {x.token_preview || short(x.id)}
            </code>
            {x.label && (
              <div className="mt-0.5 truncate text-xs text-muted-foreground">{x.label}</div>
            )}
          </div>
        ),
      },
      {
        header: t('权限角色', 'Role'),
        accessorKey: 'role',
        size: 135,
        cell: ({ row }) => <span className="font-medium">{roleLabel(row.original, t)}</span>,
      },
      {
        header: t('授权分组', 'Groups'),
        id: 'groups',
        size: 195,
        cell: ({ row: { original: x } }) => {
          if (x.is_master || x.role === 'superadmin' || x.groups?.includes('*')) {
            return (
              <span className="rounded-md bg-accent px-2 py-0.5 text-xs font-medium text-primary">
                * ({t('全部分组', 'All groups')})
              </span>
            )
          }
          const grps = x.groups?.length ? x.groups : x.name ? [x.name] : ['default']
          return (
            <div className="flex flex-wrap gap-1">
              {grps.map((g) => (
                <code key={g} className="rounded-md bg-muted px-1.5 py-0.5 text-xs text-foreground">
                  {g}
                </code>
              ))}
            </div>
          )
        },
      },
      {
        header: t('状态', 'Status'),
        id: 'status',
        size: 155,
        cell: ({ row: { original: x } }) => {
          const st = tokenState(x)
          return (
            <div className="min-w-0">
              <Status value={st} />
              {st === 'grace' && x.grace_until && (
                <div className="mt-0.5 text-[0.72rem] text-muted-foreground tabular-nums">
                  {t('至 ', 'Until ')}
                  {date(x.grace_until)}
                </div>
              )}
            </div>
          )
        },
      },
      {
        header: t('最近使用', 'Last used'),
        accessorKey: 'last_used_at',
        size: 155,
        cell: ({ row }) => date(row.original.last_used_at),
      },
      {
        header: t('令牌编号', 'ID'),
        accessorKey: 'id',
        size: 165,
        cell: ({ row }) => <RecordId label="Token ID" value={row.original.id} />,
      },
      {
        header: t('操作', 'Actions'),
        id: 'actions',
        size: 175,
        enableHiding: false,
        cell: ({ row: { original: x } }) => {
          const st = tokenState(x)
          if (x.is_master) {
            return <span className="text-xs text-muted-foreground">runboxd.env</span>
          }
          if (!can('tokens.write') || x.id === session.token_id) {
            return '—'
          }
          if (st === 'grace') {
            return (
              <Button
                variant="link"
                size="link"
                className="text-destructive"
                onClick={() => setRevokingToken(x)}
              >
                {t('立即作废', 'Revoke now')}
              </Button>
            )
          }
          if (st !== 'active') return '—'
          return (
            <div className="flex flex-wrap items-center gap-3">
              <Button variant="link" size="link" onClick={() => setEditingToken(x)}>
                {t('权限', 'Edit')}
              </Button>
              <Button variant="link" size="link" onClick={() => setRotatingToken(x)}>
                {t('轮换', 'Rotate')}
              </Button>
              <Button
                variant="link"
                size="link"
                className="text-destructive"
                onClick={() => setRevokingToken(x)}
              >
                {t('撤销', 'Revoke')}
              </Button>
            </div>
          )
        },
      },
    ],
    [can, session.token_id, t]
  )

  const auditColumns = useMemo<ColumnDef<Audit>[]>(
    () => [
      {
        header: t('时间', 'Time'),
        accessorKey: 'created_at',
        size: 155,
        cell: ({ row }) => date(row.original.created_at),
      },
      {
        header: t('事件', 'Action'),
        accessorKey: 'action',
        size: 185,
        cell: ({ row }) => <code className="whitespace-nowrap">{row.original.action}</code>,
      },
      {
        header: t('分组', 'Group'),
        accessorKey: 'group',
        size: 120,
        cell: ({ row }) => (row.original.group ? <code>{row.original.group}</code> : '—'),
      },
      {
        header: t('操作者', 'Actor'),
        accessorKey: 'actor',
        size: 170,
        cell: ({ row }) => <RecordId label={t('操作者', 'Actor')} value={row.original.actor} />,
      },
      {
        header: t('目标', 'Target'),
        accessorKey: 'target',
        size: 180,
        cell: ({ row }) => <RecordId label={t('目标', 'Target')} value={row.original.target} />,
      },
      {
        header: t('变更内容', 'Changes'),
        accessorKey: 'changes',
        size: 220,
        cell: ({ row }) => (
          <span className="block max-w-64 truncate" title={row.original.changes || ''}>
            {row.original.changes || row.original.replacement || '—'}
          </span>
        ),
      },
      {
        header: t('操作', 'Actions'),
        id: 'actions',
        size: 112,
        enableHiding: false,
        cell: ({ row: { original: item } }) => (
          <RecordDetails
            title={t('审计详情', 'Audit details')}
            fields={[
              [t('时间', 'Time'), date(item.created_at)],
              [t('事件', 'Action'), <code key="act">{item.action}</code>],
              [t('分组', 'Group'), item.group || '—'],
              [
                t('操作者', 'Actor'),
                <RecordId key="actor" full label={t('操作者', 'Actor')} value={item.actor} />,
              ],
              [
                t('目标', 'Target'),
                <RecordId key="target" full label={t('目标', 'Target')} value={item.target} />,
              ],
              [
                t('请求编号', 'Request ID'),
                item.request_id ? (
                  <RecordId key="req" full label="Request ID" value={item.request_id} />
                ) : (
                  '—'
                ),
              ],
              [t('变更内容', 'Changes'), item.changes || item.replacement || '—'],
            ]}
          />
        ),
      },
    ],
    [t]
  )

  const filterBar = (
    <div className="flex flex-wrap items-center gap-3">
      <Input
        type="search"
        value={search}
        onChange={(e) => setSearch(e.target.value)}
        className="w-64 max-w-full pointer-fine:h-9"
        placeholder={
          tab === 'audit'
            ? t('搜索事件或目标编号', 'Search action or target')
            : tab === 'groups'
              ? t('搜索分组名称或目录', 'Search group or path')
              : t('搜索令牌指纹、分组或备注', 'Search token, group or label')
        }
      />
      {search && (
        <Button
          variant="outline"
          className="px-3 pointer-fine:min-h-9"
          onClick={() => setSearch('')}
        >
          {t('重置', 'Reset')}
        </Button>
      )}
    </div>
  )

  return (
    <>
      <Tabs
        value={tab}
        onValueChange={(next) => {
          setTab(next)
          setSearch('')
        }}
        className="grid min-w-0 grid-cols-1 gap-4"
      >
        <TabsList aria-label={t('分组与令牌', 'Groups & Tokens')}>
          {canGroups && <TabsTrigger value="groups">{t('业务分组', 'Groups')}</TabsTrigger>}
          {canTokens && <TabsTrigger value="tokens">{t('访问令牌', 'Access Tokens')}</TabsTrigger>}
          {canAudit && <TabsTrigger value="audit">{t('审计记录', 'Audit Log')}</TabsTrigger>}
        </TabsList>

        {canGroups && tab === 'groups' && (
          <TabsContent value="groups">
            <DataTable<Group>
              title={t('业务分组', 'Business Groups')}
              rowKey="name"
              data={groupRows}
              columns={groupColumns}
              selectable
              loading={groupsQuery.isPending}
              error={groupsQuery.error instanceof Error ? groupsQuery.error.message : null}
              onRefresh={() => void refresh('groups')}
              exportFileName="runbox_groups"
              filters={filterBar}
              emptyText={t('暂无业务分组', 'No groups')}
              actions={
                can('groups.write') && (
                  <Button onClick={() => setCreatingGroup(true)}>
                    <Plus />
                    {t('新建业务分组', 'New Group')}
                  </Button>
                )
              }
            />
          </TabsContent>
        )}

        {canTokens && tab === 'tokens' && (
          <TabsContent value="tokens">
            <DataTable<Token>
              title={t('访问令牌', 'Access Tokens')}
              rowKey="id"
              data={tokenRows}
              columns={tokenColumns}
              selectable
              loading={tokens.isPending}
              error={tokens.error instanceof Error ? tokens.error.message : null}
              onRefresh={() => void refresh('tokens', 'groups')}
              exportFileName="runbox_tokens"
              filters={filterBar}
              emptyText={t('暂无访问令牌', 'No tokens')}
              actions={
                can('tokens.write') && (
                  <Button onClick={() => setCreatingTokenForGroup(selectedGroup || '')}>
                    <Plus />
                    {t('签发访问令牌', 'Issue Token')}
                  </Button>
                )
              }
            />
          </TabsContent>
        )}

        {canAudit && tab === 'audit' && (
          <TabsContent value="audit">
            <DataTable<Audit>
              title={t('审计记录', 'Audit Log')}
              rowKey="id"
              data={auditRows}
              columns={auditColumns}
              selectable
              loading={events.isPending}
              error={events.error instanceof Error ? events.error.message : null}
              onRefresh={() => void refresh('audit')}
              exportFileName="runbox_audit"
              filters={filterBar}
              emptyText={t('暂无审计记录', 'No audit events')}
            />
          </TabsContent>
        )}
      </Tabs>

      {creatingGroup && (
        <GroupDialog
          canIssueToken={can('tokens.write')}
          close={() => setCreatingGroup(false)}
          onSaved={(issued) => {
            setCreatingGroup(false)
            if (issued) saveSecret(issued)
            void refresh('groups', 'tokens', 'audit')
          }}
        />
      )}

      {editingGroup && (
        <GroupDialog
          initial={editingGroup}
          canIssueToken={false}
          close={() => setEditingGroup(null)}
          onSaved={() => {
            setEditingGroup(null)
            void refresh('groups', 'tokens', 'audit')
          }}
        />
      )}

      {deletingGroup && (
        <Confirm
          title={t('删除业务分组', 'Delete group')}
          body={
            deletingGroup.name +
            ' · ' +
            t(
              '仅可删除无活跃工作区的空分组，仅绑定该分组的令牌将同步撤销。',
              'Group must have zero workspaces; tokens bound solely to it will be revoked.'
            )
          }
          close={() => setDeletingGroup(null)}
          action={async () => {
            await request('groups/' + encodeURIComponent(deletingGroup.name), 'DELETE')
            toast.success(t('业务分组已删除', 'Group deleted'))
            await refresh('groups', 'tokens', 'audit')
          }}
        />
      )}

      {creatingTokenForGroup !== null && (
        <TokenGrantDialog
          defaultGroup={creatingTokenForGroup || selectedGroup}
          groups={allGroups}
          isSuperadmin={isSuperadmin}
          close={() => setCreatingTokenForGroup(null)}
          onSaved={(issued) => {
            setCreatingTokenForGroup(null)
            if (issued) saveSecret(issued)
            void refresh('tokens', 'groups', 'audit')
          }}
        />
      )}

      {editingToken && (
        <TokenGrantDialog
          initial={editingToken}
          groups={allGroups}
          isSuperadmin={isSuperadmin}
          close={() => setEditingToken(null)}
          onSaved={() => {
            setEditingToken(null)
            void refresh('tokens', 'groups', 'audit')
          }}
        />
      )}

      {rotatingToken && (
        <RotateTokenDialog
          token={rotatingToken}
          close={() => setRotatingToken(null)}
          onRotated={(issued) => {
            setRotatingToken(null)
            saveSecret(issued)
            void refresh('tokens', 'audit')
          }}
        />
      )}

      {revokingToken && (
        <Confirm
          title={t('撤销访问令牌', 'Revoke access token')}
          body={
            (revokingToken.token_preview || revokingToken.id) +
            ' · ' +
            t(
              '撤销后内存鉴权立即拦截该令牌，工作区文件保留。',
              'Takes effect immediately; files remain.'
            )
          }
          close={() => setRevokingToken(null)}
          action={async () => {
            await request('tokens/' + encodeURIComponent(revokingToken.id), 'DELETE')
            toast.success(t('访问令牌已撤销', 'Token revoked'))
            await refresh('tokens', 'groups', 'audit')
          }}
        />
      )}

      {secret && (
        <FormDialog
          title={t('保存访问令牌', 'Save Access Token')}
          description={t('令牌明文仅展示一次。', 'Shown once. Copy before closing.')}
          onClose={() => saveSecret(null)}
          footer={
            <div className="flex shrink-0 justify-end border-0 border-t border-solid border-border/70 bg-popover px-6 py-3.5">
              <Button className="min-w-24" onClick={() => saveSecret(null)}>
                {t('已保存', 'Done')}
              </Button>
            </div>
          }
        >
          <div className="flex flex-wrap items-center gap-2 text-sm">
            <strong>{roleLabel(secret, t)}</strong>
            <span className="text-muted-foreground">·</span>
            <code>{(secret.groups ?? [secret.name || 'default']).join(', ')}</code>
            <span className="text-muted-foreground">·</span>
            <RecordId label="Token ID" value={secret.id} />
          </div>
          <div className="secret-output">
            <code>{secret.token}</code>
            <CopyButton text={secret.token} />
          </div>
        </FormDialog>
      )}
    </>
  )
}
