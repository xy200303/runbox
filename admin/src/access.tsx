import { useState } from 'react'
import { ClipboardList, KeyRound, Plus } from 'lucide-react'
import type { Token, Audit } from './types'
import { useAdmin, request, refresh } from './api'
import {
  Title,
  Pending,
  Problem,
  ID,
  CopyButton,
  Status,
  Empty,
  Confirm,
  useUI,
  useAuth,
  useAction,
  date,
  bytes,
} from './ui'
import { Dialog } from './components/ui/dialog'
import { Button } from './components/ui/button'
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from './components/ui/table'

type Issued = Token & { token: string }

interface SpaceFormValues {
  name: string
  workspace_dir: string
  isolated: boolean
  isolation: 'shared' | 'dedicated' | 'ephemeral'
  image: string
  cpus: string
  memory_mb: string
  pids: string
  network_none: boolean
  runtime: '' | 'runc' | 'runsc'
  idle_ttl_seconds: string
  retention_seconds: string
}

function SpaceTokenDialog({
  initial,
  onSaved,
  close,
}: {
  initial?: Token
  onSaved: (issued?: Issued) => void
  close: () => void
}) {
  const { t } = useUI()
  const { pending, run, error } = useAction()
  const editing = Boolean(initial)
  const [form, setForm] = useState<SpaceFormValues>(() => ({
    name: initial?.name || '',
    workspace_dir: initial?.workspace_dir || '',
    isolated: Boolean(initial?.isolated),
    isolation: initial?.isolation || 'shared',
    image: initial?.image || '',
    cpus: initial?.cpus ? String(initial.cpus) : '',
    memory_mb: initial?.memory_mb ? String(initial.memory_mb) : '',
    pids: initial?.pids ? String(initial.pids) : '',
    network_none: Boolean(initial?.network_none),
    runtime: initial?.runtime || '',
    idle_ttl_seconds: initial?.idle_ttl_seconds ? String(initial.idle_ttl_seconds) : '',
    retention_seconds: initial?.retention_seconds ? String(initial.retention_seconds) : '',
  }))

  function patchForm(next: Partial<SpaceFormValues>) {
    setForm((prev) => ({ ...prev, ...next }))
  }

  return (
    <Dialog
      wide
      title={
        editing
          ? t(
              `配置业务空间 · ${initial?.name || initial?.id}`,
              `Edit Space · ${initial?.name || initial?.id}`
            )
          : t('新建业务空间与密钥 (RUNBOX_TOKEN)', 'New Business Space & RUNBOX_TOKEN')
      }
      description={t(
        '一把 RUNBOX_TOKEN 对应一个业务空间。多个后端共用环境就配置同一把密钥；需要隔离目录或容器就新建一把。调用端无需传额外分组请求头。',
        'One RUNBOX_TOKEN defines one business space. Share a token across backends to share a workspace, or issue a new token for an isolated directory and container.'
      )}
      onClose={() => {
        if (!pending) close()
      }}
      closeLabel={t('关闭', 'Close')}
    >
      <form
        className="grid gap-4"
        onSubmit={(e) => {
          e.preventDefault()
          void run(async () => {
            const payload = {
              ...(editing ? {} : { name: form.name.trim() }),
              workspace_dir: form.workspace_dir.trim(),
              isolated: form.isolated,
              isolation: form.isolation,
              image: form.image.trim(),
              cpus: form.cpus.trim() ? Number(form.cpus) : 0,
              memory_mb: form.memory_mb.trim() ? Number(form.memory_mb) : 0,
              pids: form.pids.trim() ? Number(form.pids) : 0,
              network_none: form.network_none,
              runtime: form.runtime,
              idle_ttl_seconds: form.idle_ttl_seconds.trim() ? Number(form.idle_ttl_seconds) : 0,
              retention_seconds: form.retention_seconds.trim() ? Number(form.retention_seconds) : 0,
            }
            if (editing && initial) {
              await request('tokens/' + encodeURIComponent(initial.id), 'PATCH', payload)
              onSaved()
            } else {
              const out = await request<Issued>('tokens', 'POST', payload)
              onSaved(out)
            }
          })
        }}
      >
        {!editing && (
          <label>
            {t('业务空间名称', 'Space name')}
            <input
              required
              pattern="[A-Za-z0-9._-]{1,64}"
              value={form.name}
              placeholder={t('如 bi、office、crm-prod', 'e.g. bi, office, crm-prod')}
              onChange={(e) => patchForm({ name: e.target.value })}
            />
          </label>
        )}
        <label>
          {t('独立工作目录（可选）', 'Host workspace directory (optional)')}
          <input
            value={form.workspace_dir}
            placeholder={t(
              '留空默认使用 <RUNBOX_ROOT>/spaces/<空间名>，可填 /data/bi 或 D:\\Runbox\\bi',
              'Blank uses <RUNBOX_ROOT>/spaces/<name>; or set /data/bi or D:\\Runbox\\bi'
            )}
            onChange={(e) => patchForm({ workspace_dir: e.target.value })}
          />
        </label>
        <div className="grid sm:grid-cols-2 gap-3">
          <label>
            {t('沙箱容器镜像', 'Container image')}
            <select
              value={
                ['', 'full', 'toolbox', 'minimal'].includes(form.image) ? form.image : '__custom__'
              }
              onChange={(e) => {
                if (e.target.value !== '__custom__') patchForm({ image: e.target.value })
              }}
            >
              <option value="">{t('跟随宿主机默认镜像', 'Host default image')}</option>
              <option value="full">
                {t('full（全功能科学计算/办公/编译）', 'full (complete stack)')}
              </option>
              <option value="toolbox">
                {t('toolbox（Python/Node/C++ 构建）', 'toolbox (dev & build)')}
              </option>
              <option value="minimal">
                {t('minimal（轻量基础运行时）', 'minimal (lightweight)')}
              </option>
            </select>
          </label>
          <label>
            {t('默认执行形态', 'Default container tier')}
            <select
              value={form.isolation}
              onChange={(e) =>
                patchForm({ isolation: e.target.value as SpaceFormValues['isolation'] })
              }
            >
              <option value="shared">{t('常驻容器 (shared)', 'Warm shared container')}</option>
              <option value="dedicated">
                {t('按用户按需唤醒 (dedicated)', 'Per-identity dedicated')}
              </option>
              <option value="ephemeral">
                {t('一次性强隔离即毁 (ephemeral)', 'One-shot ephemeral')}
              </option>
            </select>
          </label>
        </div>
        <label className="check">
          <input
            type="checkbox"
            checked={form.isolated}
            onChange={(e) => patchForm({ isolated: e.target.checked })}
          />
          {t(
            '为该业务空间单独启动专属容器（不与其他空间合用默认常驻容器）',
            'Run a dedicated container for this space (isolated from default shared container)'
          )}
        </label>
        <details>
          <summary>
            {t(
              '资源配额、网络与清理策略（可选）',
              'Resource limits, network & retention (optional)'
            )}
          </summary>
          <div className="grid sm:grid-cols-2 gap-3 pt-3">
            <label>
              {t('CPU 核数', 'CPUs')}
              <input
                type="number"
                min="0"
                max="256"
                step="0.5"
                value={form.cpus}
                placeholder={t('默认 2', 'Default 2')}
                onChange={(e) => patchForm({ cpus: e.target.value })}
              />
            </label>
            <label>
              {t('内存上限 (MiB)', 'Memory limit (MiB)')}
              <input
                type="number"
                min="64"
                step="128"
                value={form.memory_mb}
                placeholder={t('默认 2048', 'Default 2048')}
                onChange={(e) => patchForm({ memory_mb: e.target.value })}
              />
            </label>
            <label>
              {t('空闲自动休眠秒数 (idle_ttl)', 'Container idle sleep (seconds)')}
              <input
                type="number"
                min="0"
                value={form.idle_ttl_seconds}
                placeholder={t(
                  '0 表示常驻不休眠，如 1800 为 30 分钟',
                  '0 keeps warm; e.g. 1800 for 30m'
                )}
                onChange={(e) => patchForm({ idle_ttl_seconds: e.target.value })}
              />
            </label>
            <label>
              {t('工作区保留秒数 (retention)', 'Workspace retention (seconds)')}
              <input
                type="number"
                min="0"
                value={form.retention_seconds}
                placeholder={t('留空继承全局 7 天', 'Blank inherits host default')}
                onChange={(e) => patchForm({ retention_seconds: e.target.value })}
              />
            </label>
            <label>
              {t('容器运行时', 'OCI runtime')}
              <select
                value={form.runtime}
                onChange={(e) =>
                  patchForm({ runtime: e.target.value as SpaceFormValues['runtime'] })
                }
              >
                <option value="">{t('自动选择', 'Auto')}</option>
                <option value="runc">runc</option>
                <option value="runsc">gVisor (runsc)</option>
              </select>
            </label>
            <label className="check self-end pb-2">
              <input
                type="checkbox"
                checked={form.network_none}
                onChange={(e) => patchForm({ network_none: e.target.checked })}
              />
              {t('禁用容器外网 (--network=none)', 'Disable container network (--network=none)')}
            </label>
          </div>
        </details>
        <Problem error={error} />
        <div className="actions">
          <Button type="submit" disabled={pending || (!editing && !form.name.trim())}>
            {editing
              ? t('保存空间配置', 'Save changes')
              : t('创建并生成 RUNBOX_TOKEN', 'Create RUNBOX_TOKEN')}
          </Button>
        </div>
      </form>
    </Dialog>
  )
}

function tokenState(x: Token) {
  return x.revoked_at
    ? 'revoked'
    : x.expires_at && Date.parse(x.expires_at) <= Date.now()
      ? 'expired'
      : 'active'
}

function describeSpaceContainer(x: Token, t: (z: string, e: string) => string) {
  if (x.is_master || x.purpose === 'master') {
    return t(
      '默认常驻容器池 · 全权限（后台 + 默认空间）',
      'Default shared pool · Master (Admin + default space)'
    )
  }
  const isolated =
    x.isolated ||
    Boolean(x.workspace_dir) ||
    Boolean(x.image) ||
    Boolean(x.cpus) ||
    Boolean(x.memory_mb) ||
    Boolean(x.network_none)
  const parts: string[] = [
    isolated
      ? t('独立空间容器', 'Dedicated space container')
      : t('共用默认容器', 'Shared default container'),
  ]
  if (x.image) parts.push(x.image)
  if (x.cpus || x.memory_mb) {
    parts.push(`${x.cpus || 2}C / ${x.memory_mb ? bytes(x.memory_mb * 1024 * 1024) : '2 GiB'}`)
  }
  if (x.idle_ttl_seconds) parts.push(`idle ${x.idle_ttl_seconds}s`)
  if (x.network_none) parts.push('no-net')
  return parts.join(' · ')
}

export function Access({ audit: initialAudit = false }: { audit?: boolean }) {
  const { t } = useUI()
  const { session, can } = useAuth()
  const [audit, setAudit] = useState(initialAudit)
  const tokens = useAdmin<{ tokens: Token[] }>('tokens', !audit && can('tokens.read'), 20000)
  const events = useAdmin<{ events: Audit[] }>('audit', audit && can('audit.read'), 15000)
  const [search, filter] = useState('')
  const [creating, setCreating] = useState(false)
  const [editing, setEditing] = useState<Token | null>(null)
  const [secret, save] = useState<Issued | null>(null)
  const [target, pick] = useState<{ token: Token; rotate: boolean } | null>(null)

  function matches(row: Token | Audit) {
    return JSON.stringify(Object.values(row)).toLowerCase().includes(search.toLowerCase().trim())
  }
  function manageable(x: Token) {
    return (
      can('tokens.write') && !x.is_master && x.id !== session.token_id && tokenState(x) === 'active'
    )
  }

  const headings = audit
    ? [
        t('时间', 'Time'),
        t('操作', 'Action'),
        t('操作者', 'Actor'),
        t('目标', 'Target'),
        t('请求 ID', 'Request ID'),
        t('变更', 'Changes'),
      ]
    : [
        t('业务空间与标识', 'Space & Token ID'),
        t('宿主机工作目录', 'Host Workspace Dir'),
        t('容器与配额策略', 'Container & Limits'),
        t('状态', 'Status'),
        t('最近使用', 'Last Used'),
        t('操作', 'Actions'),
      ]
  const log = events.data?.events.filter(matches) ?? []
  const rows = tokens.data?.tokens.filter(matches) ?? []
  const query = audit ? events : tokens

  return (
    <>
      <Title
        title={audit ? t('审计记录', 'Audit Log') : t('业务空间与密钥', 'Spaces & Tokens')}
        description={
          audit
            ? t(
                '最近 100 条空间密钥与节点变更记录。',
                'Recent space token and cluster management events.'
              )
            : t(
                '不同业务配置不同 RUNBOX_TOKEN 即可隔离目录与容器；配置同一把 RUNBOX_TOKEN 即可共享环境。',
                'Assign distinct RUNBOX_TOKENs to isolate directories and containers, or share one RUNBOX_TOKEN across cooperating services.'
              )
        }
      >
        <div className="flex flex-wrap gap-2">
          {can('audit.read') && (
            <Button variant="outline" onClick={() => setAudit(!audit)}>
              {audit ? <KeyRound /> : <ClipboardList />}
              {audit ? t('返回空间密钥', 'Back to Spaces') : t('审计记录', 'Audit log')}
            </Button>
          )}
          {!audit && can('tokens.write') && (
            <Button onClick={() => setCreating(true)}>
              <Plus />
              {t('新建业务空间密钥', 'New Space Token')}
            </Button>
          )}
        </div>
      </Title>
      {(audit || can('tokens.read')) && (
        <>
          <div className="toolbar">
            <input
              type="search"
              value={search}
              onChange={(e) => filter(e.target.value)}
              placeholder={
                audit
                  ? t('筛选操作或目标编号', 'Filter by action or target ID')
                  : t(
                      '搜索业务空间名称、工作目录或 Token ID',
                      'Filter by space name, directory or token ID'
                    )
              }
            />
          </div>
          <Pending loading={query.isPending} error={query.error} />
          {query.data && (
            <section className="panel">
              {!(audit ? log.length : rows.length) ? (
                <Empty>{t('没有匹配的记录。', 'No matching entries.')}</Empty>
              ) : (
                <Table>
                  <TableHeader>
                    <TableRow>
                      {headings.map((x) => (
                        <TableHead key={x}>{x}</TableHead>
                      ))}
                    </TableRow>
                  </TableHeader>
                  <TableBody>
                    {audit
                      ? log.map((x) => (
                          <TableRow key={x.id}>
                            <TableCell>{date(x.created_at)}</TableCell>
                            <TableCell>
                              <code>{x.action}</code>
                            </TableCell>
                            <TableCell>
                              <ID value={x.actor} />
                            </TableCell>
                            <TableCell>
                              <ID value={x.target} />
                            </TableCell>
                            <TableCell>
                              {x.request_id ? <ID value={x.request_id} /> : '—'}
                            </TableCell>
                            <TableCell className="max-w-72 whitespace-normal break-all">
                              {x.changes || x.replacement || '—'}
                            </TableCell>
                          </TableRow>
                        ))
                      : rows.map((x) => {
                          const spaceLabel =
                            x.is_master || x.purpose === 'master'
                              ? 'default (Master)'
                              : x.name || x.namespaces?.join(', ') || 'business'
                          const dirLabel =
                            x.is_master || x.purpose === 'master'
                              ? '<RUNBOX_ROOT>/workspaces'
                              : x.workspace_dir ||
                                (x.isolated || x.image || x.cpus || x.memory_mb
                                  ? `<RUNBOX_ROOT>/spaces/${x.name || 'space'}`
                                  : '<RUNBOX_ROOT>/workspaces')
                          return (
                            <TableRow key={x.id}>
                              <TableCell>
                                <strong>{spaceLabel}</strong>
                                <div className="mt-1">
                                  <ID value={x.id} />
                                </div>
                              </TableCell>
                              <TableCell>
                                <code>{dirLabel}</code>
                              </TableCell>
                              <TableCell>{describeSpaceContainer(x, t)}</TableCell>
                              <TableCell>
                                <Status value={tokenState(x)} />
                              </TableCell>
                              <TableCell>{date(x.last_used_at)}</TableCell>
                              <TableCell>
                                {manageable(x) ? (
                                  <div className="flex flex-wrap gap-2">
                                    <button className="link" onClick={() => setEditing(x)}>
                                      {t('配置', 'Edit')}
                                    </button>
                                    <button
                                      className="link"
                                      onClick={() => pick({ token: x, rotate: true })}
                                    >
                                      {t('轮换', 'Rotate')}
                                    </button>
                                    <button
                                      className="link text-danger"
                                      onClick={() => pick({ token: x, rotate: false })}
                                    >
                                      {t('撤销', 'Revoke')}
                                    </button>
                                  </div>
                                ) : x.is_master ? (
                                  <span className="muted">
                                    {t('由 runboxd.env 管理', 'Managed in runboxd.env')}
                                  </span>
                                ) : null}
                              </TableCell>
                            </TableRow>
                          )
                        })}
                  </TableBody>
                </Table>
              )}
            </section>
          )}
        </>
      )}
      {creating && (
        <SpaceTokenDialog
          close={() => setCreating(false)}
          onSaved={(out) => {
            setCreating(false)
            if (out) save(out)
            void refresh('tokens', 'audit')
          }}
        />
      )}
      {editing && (
        <SpaceTokenDialog
          initial={editing}
          close={() => setEditing(null)}
          onSaved={() => {
            setEditing(null)
            void refresh('tokens', 'audit')
          }}
        />
      )}
      {target && (
        <Confirm
          title={
            target.rotate
              ? t('轮换空间密钥', 'Rotate space token')
              : t('撤销空间密钥', 'Revoke space token')
          }
          body={
            (target.token.name || target.token.id) +
            ' · ' +
            t(
              '原密钥将立即失效，宿主机工作区目录数据保留。',
              'The previous secret will stop working immediately; workspace files on disk are preserved.'
            )
          }
          close={() => pick(null)}
          action={async () => {
            const path = 'tokens/' + encodeURIComponent(target.token.id)
            if (target.rotate) {
              const out = await request<Issued>(path + '/rotate', 'POST')
              save(out)
              await refresh('tokens', 'audit')
            } else {
              await request(path, 'DELETE')
              await refresh('tokens', 'audit')
            }
          }}
        />
      )}
      {secret && (
        <Dialog
          title={t('复制业务空间 RUNBOX_TOKEN', 'Copy Space RUNBOX_TOKEN')}
          closeLabel={t('关闭', 'Close')}
          onClose={() => save(null)}
          description={t(
            '密钥明文仅展示一次。直接将其配置为对应后端服务的 RUNBOX_TOKEN 即可生效。',
            'Shown only once. Configure this value as RUNBOX_TOKEN in your backend service.'
          )}
        >
          <div className="mb-2">
            <strong>{secret.name || 'business'}</strong> · <ID value={secret.id} />
          </div>
          <div className="secret-output">
            <code>{secret.token}</code>
            <CopyButton text={secret.token} />
          </div>
          <div className="actions">
            <Button onClick={() => save(null)}>{t('已保存', 'Done')}</Button>
          </div>
        </Dialog>
      )}
    </>
  )
}
