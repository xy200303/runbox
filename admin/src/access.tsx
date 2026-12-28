import { useEffect, useMemo, useState } from 'react'
import { Plus } from 'lucide-react'
import { toast } from 'sonner'
import type { ColumnDef } from '@tanstack/react-table'
import type { Group, GroupNetworkMode, Token } from './types'
import { useAdmin, request, refresh } from './api'
import { DataTable, RecordId } from './components/data-table'
import { FormDialog } from './components/modals'
import { Button } from './components/ui/button'
import { Input } from './components/ui/input'
import { Tabs, TabsContent, TabsList, TabsTrigger } from './components/ui/tabs'
import {
  CopyButton,
  Status,
  Confirm,
  useUI,
  useAuth,
  useGroupScope,
  date,
  bytes,
  short,
} from './ui'
import { DirectoryPage } from './directory'
import { GroupDialog } from './access/group-dialog'
import { TokenGrantDialog } from './access/token-dialog'
import { RotateTokenDialog } from './access/rotate-dialog'
import { AuditList } from './access/audit-list'
import type { Issued } from './access/forms'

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
  const { group } = useGroupScope()
  return <AccessPanel key={group} hash={hash} />
}

function AccessPanel({ hash }: { hash: string }) {
  const { t } = useUI()
  const { session, can, isSuperadmin } = useAuth()
  const { group: selectedGroup, groups: cachedGroups } = useGroupScope()

  const [library, setLibrary] = useState('')
  const manageAssets =
    isSuperadmin ||
    (session.token_role === 'group_admin' &&
      (!session.namespaces?.length || session.namespaces.includes('*')))
  useEffect(() => setLibrary(''), [hash])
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
        size: 258,
        enableHiding: false,
        cell: ({ row: { original: g } }) => (
          <div className="flex flex-wrap items-center gap-3">
            {manageAssets && (
              <Button variant="link" size="link" onClick={() => setLibrary(g.name)}>
                {t('共享目录', 'Shared files')}
              </Button>
            )}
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
    [can, manageAssets, t]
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
          if (x.is_master || x.id === 'tok_env_readonly') {
            return (
              <span className="text-xs text-muted-foreground">
                {t('由环境变量管理', 'Managed by environment')}
              </span>
            )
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

  if (library && manageAssets && canGroups && tab === 'groups')
    return (
      <DirectoryPage
        key={library}
        workspace={{ shared: true, group: library }}
        close={() => setLibrary('')}
      />
    )
  if (hash === '#audit' && canAudit)
    return (
      <>
        <div className="text-sm text-muted-foreground">
          {t(
            '查看谁在什么时候修改了配置、管理了令牌或访问了工作区目录。时间按当前设备显示。',
            'Review configuration changes, token operations and directory access in local time.'
          )}
        </div>
        <AuditList keyword={keyword} selectedGroup={selectedGroup} filterBar={filterBar} />
      </>
    )
  return (
    <>
      <div className="text-sm text-muted-foreground">
        {t(
          '分组决定工作区存放位置和沙箱资源。令牌决定谁能使用这些分组、可以执行哪些操作。',
          'Groups define storage and sandbox resources. Tokens grant access to groups and actions.'
        )}
      </div>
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
          key={editingGroup.name}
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
          key={editingToken.id}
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
