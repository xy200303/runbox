import { useState } from 'react'
import { Plus } from 'lucide-react'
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

const business = ['execute', 'files.read', 'files.write', 'workspace.delete', 'metrics.read']
type Issued = Token & { token: string }

function NewToken({ issued, close }: { issued: (out: Issued) => void; close: () => void }) {
  const { t } = useUI()
  const { session } = useAuth()
  const [purpose, set] = useState('business')
  const [scope, names] = useState(session.namespaces?.join(', ') || '')
  const [permissions, grant] = useState<string[]>(['files.read'])
  const { pending, run, error } = useAction()
  const limited = !!session.namespaces?.length
  const list = purpose === 'business' ? business : session.permissions
  const restricted = scope.trim().length > 0
  const available = list.filter(
    (p) =>
      !restricted ||
      ![
        'metrics.read',
        'settings.read',
        'settings.write',
        'nodes.read',
        'nodes.write',
        'join.reveal',
        'join.rotate',
        'join.configure',
      ].includes(p)
  )
  return (
    <Dialog
      title={t('创建 Token', 'Create token')}
      onClose={() => {
        if (!pending) close()
      }}
      closeLabel={t('关闭', 'Close')}
    >
      <form
        className="grid gap-4"
        onSubmit={(e) => {
          e.preventDefault()
          const date = new FormData(e.currentTarget).get('expiry')
          void run(async () => {
            const expires_at = date
              ? new Date(String(date)).toISOString()
              : session.grant_expires_at || undefined
            const namespaces = scope
              .split(',')
              .map((s) => s.trim())
              .filter(Boolean)
            if ((limited || restricted) && !namespaces.length)
              throw new Error(t('请指定命名空间。', 'Enter at least one namespace.'))
            issued(
              await request<Issued>('tokens', 'POST', {
                purpose,
                permissions: permissions.filter((p) => available.includes(p)),
                namespaces,
                expires_at,
              })
            )
          })
        }}
      >
        <label>
          {t('用途', 'Purpose')}
          <select
            value={purpose}
            onChange={(e) => {
              set(e.target.value)
              grant([])
            }}
          >
            <option value="business">{t('业务调用', 'Business')}</option>
            {!limited && <option value="admin">{t('管理', 'Administration')}</option>}
          </select>
        </label>
        <label>
          {t('命名空间', 'Namespaces')}
          <input
            value={scope}
            required={limited}
            placeholder={t(
              '留空允许全部，多个用逗号分隔',
              'Blank for all, separate names with commas'
            )}
            onChange={(e) => names(e.target.value)}
          />
        </label>
        <fieldset>
          <legend>{t('权限', 'Permissions')}</legend>
          <div className="grants">
            {available.map((p) => (
              <label className="check" key={p}>
                <input
                  type="checkbox"
                  checked={permissions.includes(p)}
                  onChange={(e) =>
                    grant(
                      e.target.checked ? [...permissions, p] : permissions.filter((x) => x !== p)
                    )
                  }
                />
                {p}
              </label>
            ))}
          </div>
        </fieldset>
        <label>
          {t('到期时间（本地时间）', 'Expiry (local time)')}
          <input name="expiry" type="datetime-local" />
        </label>
        <p className="hint">
          {session.grant_expires_at
            ? t('最晚到期时间 ', 'Latest expiry ') + date(session.grant_expires_at)
            : t('留空时长期有效。', 'Leave empty for no expiration.')}
        </p>
        <Problem error={error} />
        <div className="actions">
          <Button disabled={!permissions.some((p) => available.includes(p)) || pending}>
            {t('创建', 'Create')}
          </Button>
        </div>
      </form>
    </Dialog>
  )
}

function state(x: Token) {
  return x.revoked_at
    ? 'revoked'
    : x.expires_at && Date.parse(x.expires_at) <= Date.now()
      ? 'expired'
      : 'active'
}

export function Access({ audit }: { audit: boolean }) {
  const { t } = useUI()
  const { session, can } = useAuth()
  const tokens = useAdmin<{ tokens: Token[] }>('tokens', !audit && can('tokens.read'), 20000)
  const events = useAdmin<{ events: Audit[] }>('audit', audit, 15000)
  const [search, filter] = useState('')
  const [create, show] = useState(false)
  const [secret, save] = useState<Issued | null>(null)
  const [target, pick] = useState<{ token: Token; rotate: boolean } | null>(null)
  function matches(row: Token | Audit) {
    return JSON.stringify(Object.values(row)).toLowerCase().includes(search.toLowerCase().trim())
  }
  function issued(value: Issued) {
    show(false)
    save(value)
    void refresh('tokens', 'audit')
  }
  function manageable(x: Token) {
    return (
      can('tokens.write') &&
      x.id !== session.token_id &&
      state(x) === 'active' &&
      (x.purpose === 'business' || (!session.namespaces?.length && x.permissions.every(can))) &&
      (!session.grant_expires_at ||
        (!!x.expires_at && Date.parse(x.expires_at) <= Date.parse(session.grant_expires_at)))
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
        'Token ID',
        t('用途', 'Purpose'),
        t('状态', 'Status'),
        t('权限与范围', 'Scope'),
        t('最后使用', 'Last used'),
        t('到期', 'Expires'),
        t('操作', 'Actions'),
      ]
  const log = events.data?.events.filter(matches) ?? []
  const rows = tokens.data?.tokens.filter(matches) ?? []
  const rotate = t('轮换 Token', 'Rotate token'),
    revoke = t('撤销 Token', 'Revoke token')
  const query = audit ? events : tokens
  return (
    <>
      <Title
        title={audit ? t('审计日志', 'Audit log') : t('访问令牌', 'Tokens')}
        description={
          audit
            ? t('最近 100 条授权范围内的管理记录。', 'Last 100 management events in your scope.')
            : t(
                '分开管理业务调用和管理端访问。',
                'Manage business and administration access separately.'
              )
        }
      >
        {!audit && can('tokens.write') && (
          <Button onClick={() => show(true)}>
            <Plus />
            {t('创建 Token', 'Create token')}
          </Button>
        )}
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
                  ? t('筛选操作、编号或请求 ID', 'Filter by action, ID or request')
                  : t('筛选 Token、权限或租户', 'Filter tokens, grants or namespaces')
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
                      : rows.map((x) => (
                          <TableRow key={x.id}>
                            <TableCell>
                              <ID value={x.id} />
                              {x.id === session.token_id && (
                                <p className="hint mt-1">{t('当前会话', 'Current session')}</p>
                              )}
                            </TableCell>
                            <TableCell>
                              {x.purpose === 'admin' ? t('管理', 'Admin') : t('业务', 'Business')}
                            </TableCell>
                            <TableCell>
                              <Status value={state(x)} />
                              {x.revocation && (
                                <p className="hint mt-1">
                                  {Date.parse(x.revocation.access_until) <= Date.now() ? (
                                    t('短期凭据已过期', 'Access tokens expired')
                                  ) : (
                                    <>
                                      {t('撤销已同步', 'Revocations synced')}{' '}
                                      {x.revocation.confirmed}/{x.revocation.workers}
                                      <br />
                                      {t('最晚失效', 'Valid until at most')}{' '}
                                      {date(x.revocation.access_until)}
                                    </>
                                  )}
                                </p>
                              )}
                            </TableCell>
                            <TableCell>
                              <details className="node-info">
                                <summary>
                                  {x.namespaces?.join(', ') || t('全部', 'All')} ·{' '}
                                  {x.permissions.length}
                                </summary>
                                <div>{x.permissions.join(', ')}</div>
                              </details>
                            </TableCell>
                            <TableCell>{date(x.last_used_at)}</TableCell>
                            <TableCell>{date(x.expires_at)}</TableCell>
                            <TableCell>
                              {manageable(x) && (
                                <>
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
                                </>
                              )}
                            </TableCell>
                          </TableRow>
                        ))}
                  </TableBody>
                </Table>
              )}
            </section>
          )}
        </>
      )}
      {create && <NewToken issued={issued} close={() => show(false)} />}
      {target && (
        <Confirm
          title={target.rotate ? rotate : revoke}
          body={
            target.token.id + ' · ' + t('旧凭据将失效。', 'The existing credential will expire.')
          }
          close={() => pick(null)}
          action={async () => {
            const path = 'tokens/' + encodeURIComponent(target.token.id)
            if (target.rotate) issued(await request<Issued>(path + '/rotate', 'POST'))
            else {
              await request(path, 'DELETE')
              await refresh('tokens', 'audit')
            }
          }}
        />
      )}
      {secret && (
        <Dialog
          title={t('保存新 Token', 'Save new token')}
          closeLabel={t('关闭', 'Close')}
          onClose={() => save(null)}
          description={t(
            '原文仅显示一次，请立即存入密钥管理服务。',
            'Shown only once. Save this token in your secret manager.'
          )}
        >
          <ID value={secret.id} />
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
