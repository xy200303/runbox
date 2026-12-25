import { createContext, useContext, useEffect, useState } from 'react'
import type { ReactNode } from 'react'
import { AlertCircle, Check, Copy, LoaderCircle, Moon, Sun, Languages } from 'lucide-react'
import { ApiError } from './api'
import { Dialog } from './components/ui/dialog'
import type { Session } from './types'

type I18n = (zh: string, en: string) => string
export const Preferences = createContext<{
  t: I18n
  dark: boolean
  toggleTheme: () => void
  toggleLang: () => void
}>({ t: (z) => z, dark: false, toggleTheme() {}, toggleLang() {} })
export const User = createContext<Session | null>(null)
export const useUI = () => useContext(Preferences)
export function useAuth() {
  const session = useContext(User)!
  return {
    session,
    can: (p: string) => session.permissions.includes(p),
    cluster: session.role === 'controller' || session.role === 'primary',
  }
}

export function PreferencesBar() {
  const { t, dark, toggleLang, toggleTheme } = useUI()
  return (
    <div className="flex gap-1 items-center">
      <button className="icon" onClick={toggleLang} title={t('Switch to English', '切换到中文')}>
        <Languages />
      </button>
      <button
        className="icon"
        onClick={toggleTheme}
        title={dark ? t('浅色模式', 'Light mode') : t('深色模式', 'Dark mode')}
      >
        {dark ? <Sun /> : <Moon />}
      </button>
    </div>
  )
}
export function Brand() {
  return (
    <div className="brand">
      <img width={32} height={32} alt="" src="/mark.svg" />
      Runbox
    </div>
  )
}
export function bytes(n?: number) {
  if (n == null || !Number.isFinite(n)) return '—'
  let i = 0
  while (n >= 1024 && i < 4) {
    n /= 1024
    i++
  }
  return Number(n.toFixed(i ? 1 : 0)) + ' ' + ['B', 'KiB', 'MiB', 'GiB', 'TiB'][i]
}
export function date(value?: string) {
  return value
    ? new Date(value).toLocaleString(document.documentElement.lang, {
        month: 'short',
        day: 'numeric',
        hour: '2-digit',
        minute: '2-digit',
        second: '2-digit',
        hour12: false,
      })
    : '—'
}
export function short(value: string) {
  return value.length > 23 ? value.slice(0, 12) + '…' + value.slice(-6) : value
}
export function CopyButton({ text, label }: { text: string; label?: string }) {
  const { t } = useUI()
  const [copied, set] = useState<'success' | 'failure' | null>(null)
  useEffect(() => {
    if (!copied) return
    const id = setTimeout(() => set(null), 2200)
    return () => clearTimeout(id)
  }, [copied])
  const title =
    copied === 'success'
      ? t('已复制', 'Copied')
      : copied === 'failure'
        ? t('请手动复制', 'Copy manually')
        : label || t('复制', 'Copy')
  return (
    <button
      type="button"
      className={label ? 'btn' : 'icon mini'}
      title={title}
      aria-label={title}
      onClick={async () => {
        try {
          await navigator.clipboard.writeText(text)
          set('success')
        } catch {
          set('failure')
        }
      }}
    >
      {copied === 'success' ? <Check /> : copied ? <AlertCircle /> : <Copy />}
      {label && title}
    </button>
  )
}
export function ID({ value }: { value: string }) {
  return (
    <span className="id">
      <code title={value}>{short(value)}</code>
      <CopyButton text={value} />
    </span>
  )
}
export function Problem({ error }: { error: unknown }) {
  const { t } = useUI()
  if (!error) return null
  const status = error instanceof ApiError ? error.status : 0
  const text =
    status === 401
      ? t('Token 无效或已过期，请重新登录。', 'Invalid or expired token. Sign in again.')
      : status === 403
        ? t(
            '当前凭据无权执行此操作。请检查授权范围。',
            'Your token does not permit this action. Check its scope.'
          )
        : status === 429
          ? t('尝试过于频繁，请稍后重试。', 'Too many attempts. Please try again later.')
          : status === 503
            ? t(
                '服务暂不可用，请检查节点和存储连接。',
                'Service unavailable. Check node and storage connectivity.'
              )
            : error instanceof Error
              ? error.message
              : t('请求失败，请重试。', 'Request failed. Retry.')
  return (
    <div role="alert" className="problem">
      <AlertCircle />
      {text}
    </div>
  )
}
export function useAction() {
  const [pending, busy] = useState(false)
  const [error, setError] = useState<unknown>()
  async function run(action: () => Promise<void>) {
    if (pending) return
    busy(true)
    setError(null)
    try {
      await action()
    } catch (e) {
      setError(e)
    } finally {
      busy(false)
    }
  }
  return { pending, error, run }
}
export function Pending({ error, loading }: { error: unknown; loading: boolean }) {
  const { t } = useUI()
  if (error) return <Problem error={error} />
  if (!loading) return null
  return (
    <div role="status" className="blank">
      <LoaderCircle className="spin" />
      {t('加载中', 'Loading')}
    </div>
  )
}
export function Empty({ children }: { children: ReactNode }) {
  return <div className="blank">{children}</div>
}
export function Confirm({
  title,
  body,
  action,
  close,
  destructive = true,
}: {
  title: string
  body: string
  action: () => Promise<void>
  close: () => void
  destructive?: boolean
}) {
  const { t } = useUI()
  const { pending, error, run } = useAction()
  return (
    <Dialog
      title={title}
      description={body}
      closeLabel={t('关闭', 'Close')}
      onClose={() => {
        if (!pending) close()
      }}
    >
      <Problem error={error} />
      <div className="actions">
        <button className="btn" disabled={pending} onClick={close}>
          {t('取消', 'Cancel')}
        </button>
        <button
          className={destructive ? 'btn danger' : 'btn primary'}
          disabled={pending}
          onClick={() =>
            run(async () => {
              await action()
              close()
            })
          }
        >
          {title}
        </button>
      </div>
    </Dialog>
  )
}
export function Status({ value }: { value: string }) {
  const { t } = useUI()
  const labels: Record<string, string> = {
    pending: '待审批',
    checking: '检查中',
    ready: '已就绪',
    draining: '排空中',
    offline: '已离线',
    revoked: '已撤销',
    active: '有效',
    expired: '已过期',
    failed: '失败',
    succeeded: '已完成',
    canceled: '已取消',
    timed_out: '已超时',
    running: '运行中',
    applied: '已生效',
    updating: '待应用',
  }
  const mood = ['ready', 'active', 'running', 'succeeded', 'applied'].includes(value)
    ? 'ok'
    : ['offline', 'failed', 'timed_out'].includes(value)
      ? 'bad'
      : ['expired', 'canceled', 'revoked'].includes(value)
        ? 'dim'
        : 'wait'
  return (
    <span className={'status ' + mood}>{t(labels[value] ?? value, value.replace('_', ' '))}</span>
  )
}
export function Title({
  title,
  description,
  children,
}: {
  title: string
  description?: string
  children?: ReactNode
}) {
  return (
    <div className="page-heading">
      <div>
        <h1>{title}</h1>
        {description && <p className="muted">{description}</p>}
      </div>
      {children}
    </div>
  )
}
