import { createContext, useContext, useEffect, useState } from 'react'
import type { ReactNode } from 'react'
import { Check, CircleAlert, Copy, Inbox, Languages, LoaderCircle, Moon, Sun } from 'lucide-react'
import { toast } from 'sonner'
import { ApiError } from './api'
import { Button } from './components/ui/button'
import { ConfirmModal } from './components/modals'
import { PaletteMenu } from './components/palette-menu'
import type { Group, Session, TerminationReason } from './types'

type I18n = (zh: string, en: string) => string

export const Preferences = createContext<{
  t: I18n
  zh: boolean
  dark: boolean
  toggleTheme: () => void
  toggleLang: () => void
  setLang: (zh: boolean) => void
}>({
  t: (z) => z,
  zh: true,
  dark: false,
  toggleTheme() {},
  toggleLang() {},
  setLang() {},
})

export const User = createContext<Session | null>(null)
export const GroupScope = createContext<{
  group?: string
  setGroup: (group?: string) => void
  range: string
  setRange: (value: string) => void
  groups: Group[]
  isSuperadmin: boolean
}>({
  group: undefined,
  setGroup() {},
  range: '24h',
  setRange() {},
  groups: [],
  isSuperadmin: false,
})

export const useUI = () => useContext(Preferences)
export const useGroupScope = () => useContext(GroupScope)

export function useAuth() {
  const session = useContext(User)!
  const isSuperadmin = session.token_role === 'superadmin'
  return {
    session,
    isSuperadmin,
    can: (p: string) => isSuperadmin || session.permissions.includes(p),
    cluster: Boolean(session.cluster || session.role === 'primary'),
  }
}

export function AuthControls() {
  const { t, zh, dark, toggleLang, toggleTheme } = useUI()
  return (
    <div className="flex items-center gap-0.5">
      <Button
        variant="ghost"
        className="px-2.5"
        onClick={toggleLang}
        title={t('Switch to English', '切换到中文')}
        aria-label={t('Switch to English', '切换到中文')}
      >
        <Languages aria-hidden="true" />
        {zh ? 'EN' : '中文'}
      </Button>
      <PaletteMenu />
      <Button
        variant="ghost"
        size="icon"
        className="pointer-fine:size-9"
        onClick={toggleTheme}
        title={dark ? t('浅色模式', 'Light mode') : t('深色模式', 'Dark mode')}
        aria-label={dark ? t('浅色模式', 'Light mode') : t('深色模式', 'Dark mode')}
      >
        {dark ? <Sun aria-hidden="true" /> : <Moon aria-hidden="true" />}
      </Button>
    </div>
  )
}

export function Brand() {
  return (
    <div className="flex min-w-0 items-center gap-2.5">
      <img width={32} height={32} alt="" src="./mark.svg" className="shrink-0" />
      <span className="truncate text-lg font-semibold tracking-tight text-foreground">Runbox</span>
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
        month: '2-digit',
        day: '2-digit',
        hour: '2-digit',
        minute: '2-digit',
        second: '2-digit',
        hour12: false,
      })
    : '—'
}

export function short(value: string) {
  return value.length > 18 ? value.slice(0, 8) + '…' + value.slice(-4) : value
}

export function CopyButton({ text, label }: { text: string; label?: string }) {
  const { t } = useUI()
  const [copied, set] = useState(false)
  useEffect(() => {
    if (!copied) return
    const id = setTimeout(() => set(false), 1800)
    return () => clearTimeout(id)
  }, [copied])
  const textLabel = copied ? t('已复制', 'Copied') : (label ?? t('复制', 'Copy'))
  return (
    <Button
      variant={label ? 'outline' : 'ghost'}
      size={label ? 'default' : 'icon'}
      className={label ? 'pointer-fine:min-h-9' : 'pointer-fine:size-7'}
      title={textLabel}
      aria-label={textLabel}
      onClick={async () => {
        try {
          await navigator.clipboard.writeText(text)
          set(true)
          toast.success(t('已复制', 'Copied'))
        } catch {
          toast.error(t('复制失败', 'Copy failed'))
        }
      }}
    >
      {copied ? <Check className="size-3.5 text-success" /> : <Copy className="size-3.5" />}
      {label ? textLabel : null}
    </Button>
  )
}

export function ID({ value }: { value: string }) {
  if (!value) return <span>—</span>
  return (
    <span className="inline-flex max-w-full items-center gap-1">
      <code title={value} className="min-w-0 truncate font-mono text-[0.8125rem]">
        {short(value)}
      </code>
      <CopyButton text={value} />
    </span>
  )
}

export function errorMessage(error: unknown, t: I18n) {
  const status = error instanceof ApiError ? error.status : 0
  return status === 401
    ? t('令牌无效或已过期，请重新登录。', 'Invalid or expired token.')
    : status === 403
      ? t('当前令牌无此操作权限。', 'Permission denied for this token.')
      : status === 429
        ? t('请求过于频繁，请稍后再试。', 'Too many attempts. Try again shortly.')
        : status === 503
          ? t('服务暂不可用，请检查节点状态。', 'Service unavailable.')
          : error instanceof Error
            ? error.message
            : t('请求失败，请重试。', 'Request failed.')
}

export function Problem({ error }: { error: unknown }) {
  const { t } = useUI()
  if (!error) return null
  const text = errorMessage(error, t)
  return (
    <div
      role="alert"
      className="flex items-center gap-2 rounded-xl border border-solid border-destructive/22 bg-destructive/6 px-3.5 py-2.5 text-[0.84375rem] leading-snug text-destructive"
    >
      <CircleAlert className="size-4 shrink-0" />
      <span className="[overflow-wrap:anywhere]">{text}</span>
    </div>
  )
}

export function useAction() {
  const { t } = useUI()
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
      toast.error(errorMessage(e, t))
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
    <div
      role="status"
      className="flex min-h-36 items-center justify-center gap-2 ui-panel p-6 text-sm text-muted-foreground"
    >
      <LoaderCircle className="size-4 text-primary motion-safe:animate-spin" />
      <span>{t('加载中', 'Loading')}</span>
    </div>
  )
}

export function Empty({ children }: { children: ReactNode }) {
  return (
    <div className="flex min-h-44 flex-col items-center justify-center gap-3 py-8 text-center text-sm text-muted-foreground">
      <span className="grid size-11 place-items-center rounded-full bg-muted/75 text-muted-foreground">
        <Inbox className="size-5" />
      </span>
      <div>{children}</div>
    </div>
  )
}

export function Confirm({
  title,
  body,
  action,
  close,
  destructive = true,
}: {
  title: string
  body: ReactNode
  action: () => Promise<void>
  close: () => void
  destructive?: boolean
}) {
  const { pending, run } = useAction()
  return (
    <ConfirmModal
      open
      title={title}
      description={body}
      confirmText={title}
      danger={destructive}
      loading={pending}
      onCancel={close}
      onConfirm={() =>
        void run(async () => {
          await action()
          close()
        })
      }
    />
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
    grace: '宽限期',
    active: '有效',
    expired: '已过期',
    failed: '失败',
    succeeded: '已完成',
    canceled: '已取消',
    timed_out: '已超时',
    running: '运行中',
    applied: '已生效',
    updating: '同步中',
  }
  const tone = ['ready', 'active', 'succeeded', 'applied'].includes(value)
    ? 'text-success'
    : value === 'running'
      ? 'text-primary'
      : ['offline', 'failed', 'timed_out'].includes(value)
        ? 'text-destructive'
        : ['expired', 'canceled', 'revoked'].includes(value)
          ? 'text-muted-foreground'
          : 'text-warning'
  const dot = ['ready', 'active', 'succeeded', 'applied'].includes(value)
    ? 'bg-success'
    : value === 'running'
      ? 'bg-primary'
      : ['offline', 'failed', 'timed_out'].includes(value)
        ? 'bg-destructive'
        : ['expired', 'canceled', 'revoked'].includes(value)
          ? 'bg-muted-foreground/60'
          : 'bg-warning'
  return (
    <span className={`inline-flex items-center gap-1.5 text-[0.8125rem] font-medium ${tone}`}>
      <span className={`size-1.75 shrink-0 rounded-full ${dot}`} aria-hidden="true" />
      {t(labels[value] ?? value, value.replace('_', ' '))}
    </span>
  )
}

export function terminationLabel(reason: TerminationReason | undefined, t: I18n): string | null {
  switch (reason) {
    case 'oom_killed':
      return t('内存超限 (OOM)', 'OOM killed')
    case 'pids_limit':
      return t('进程数超限', 'PID limit')
    case 'timeout':
      return t('超时终止', 'Timeout')
    case 'canceled':
      return t('已取消', 'Canceled')
    default:
      return null
  }
}

export function exportCsv(filename: string, headers: string[], rows: (string | number)[][]) {
  const escapeCell = (cell: string | number) => {
    const str = String(cell ?? '')
    return /[",\n\r]/.test(str) ? `"${str.replace(/"/g, '""')}"` : str
  }
  const lines = [headers.map(escapeCell).join(','), ...rows.map((r) => r.map(escapeCell).join(','))]
  const blob = new Blob(['\ufeff' + lines.join('\r\n')], { type: 'text/csv;charset=utf-8;' })
  const url = URL.createObjectURL(blob)
  const link = document.createElement('a')
  link.href = url
  link.download = filename
  link.click()
  URL.revokeObjectURL(url)
}
