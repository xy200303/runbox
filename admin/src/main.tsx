import { useEffect, useState, lazy, Suspense, useRef } from 'react'
import { createRoot } from 'react-dom/client'
import { QueryClientProvider, useQuery } from '@tanstack/react-query'
import { ArrowRight, Eye, EyeOff, KeyRound, RefreshCw } from 'lucide-react'
import { AuthenticatedLayout } from './components/layout/authenticated-layout'
import { Navigation, usePages } from './components/layout/app-sidebar'
import { Header } from './components/layout/header'
import { Main } from './components/layout/main'
import { Button } from './components/ui/button'
import { Input } from './components/ui/input'
import { ApiError, cache, request } from './api'
import {
  Brand,
  Empty,
  Preferences,
  PreferencesBar,
  Problem,
  User,
  useUI,
  useAuth,
  useAction,
  Pending,
} from './ui'
import type { Cluster, Overview, Session } from './types'
import { Access } from './access'
import { SettingsPage } from './settings'
import { Tenants, Tasks } from './workloads'
import { Nodes } from './nodes'
import '@fontsource-variable/space-grotesk'
import '@fontsource/ibm-plex-mono/latin-400.css'
import './styles/index.css'
import './styles/runbox.css'

const Dashboard = lazy(() => import('./dashboard'))

function Login({ login, expired }: { login: (s: Session) => void; expired: boolean }) {
  const { t } = useUI()
  const { pending, error, run } = useAction()
  const [show, setShow] = useState(false)
  return (
    <main className="sign-in">
      <div className="sign-in-form">
        <header>
          <Brand />
          <PreferencesBar />
        </header>
        <form
          autoComplete="off"
          onSubmit={(event) => {
            event.preventDefault()
            const field = event.currentTarget.elements.namedItem('credential') as HTMLInputElement
            const value = field.value.trim()
            field.value = ''
            setShow(false)
            if (value)
              void run(async () =>
                login(await request<Session>('session', 'POST', undefined, value))
              )
          }}
        >
          <h1>{t('登录 Runbox 管理台', 'Sign in to Runbox Admin')}</h1>
          <p className="muted">
            {t(
              '输入宿主机主 RUNBOX_TOKEN（可在终端执行 runbox token 查看）以管理业务空间、容器与节点。',
              'Enter your host master RUNBOX_TOKEN (run `runbox token` on the host) to manage spaces, containers and nodes.'
            )}
          </p>
          {expired && !error && (
            <p role="status">
              {t('会话已结束，请重新登录。', 'Your session ended. Please sign in again.')}
            </p>
          )}
          <label htmlFor="credential">{t('主密钥 (RUNBOX_TOKEN)', 'Master RUNBOX_TOKEN')}</label>
          <div className="secret-input">
            <KeyRound />
            <Input
              id="credential"
              name="credential"
              autoComplete="off"
              spellCheck={false}
              disabled={pending}
              type={show ? 'text' : 'password'}
              required
              placeholder={t('粘贴主 RUNBOX_TOKEN', 'Paste master RUNBOX_TOKEN')}
            />
            <button
              type="button"
              className="icon"
              onClick={() => setShow(!show)}
              aria-label={show ? t('隐藏', 'Hide') : t('显示', 'Show')}
            >
              {show ? <EyeOff /> : <Eye />}
            </button>
          </div>
          <Problem error={error} />
          <Button type="submit" className="w-full h-11" disabled={pending}>
            {t('登录', 'Sign in')}
            <ArrowRight />
          </Button>
        </form>
        <footer>{t('单端口 :8099 统一管理与沙箱网关', 'Single-port :8099 unified gateway')}</footer>
      </div>
      <div className="blueprint" aria-hidden="true">
        <svg viewBox="0 0 640 650" fill="none">
          <defs>
            <pattern id="grid" width="56" height="28" patternUnits="userSpaceOnUse">
              <path d="M0 0L56 28M56 0L0 28" stroke="white" opacity=".18" />
            </pattern>
          </defs>
          <rect width="640" height="650" fill="url(#grid)" />
          <g transform="translate(320 322)" stroke="white" strokeWidth="1.6" strokeLinejoin="round">
            {Array.from({ length: 5 }, (_, i) => (
              <path
                key={i}
                transform={'translate(0 ' + i * 26 + ')'}
                opacity={1 - i * 0.17}
                fill="#2758e1"
                d="M-166 -16L0 -99L166 -16L0 67Z"
              />
            ))}
            <path d="M-166 -16L0 67V171L-166 88Z" fill="#679bff" fillOpacity=".78" />
            <path d="M166 -16L0 67V171L166 88Z" fill="#1740b5" fillOpacity=".92" />
            <path
              d="M-166 -16V-102L-109 -130V-44M166 -16V-102L109 -130V-44"
              strokeDasharray="4 5"
            />
            <path
              d="M-166 -102L-109 -130V-69L0 -14L109 -69V-130L166 -102V-16L0 67L-166 -16Z"
              fill="#558cff"
            />
            <path d="M0 -14L109 -69V-130L166 -102V-16L0 67Z" fill="#2046ba" />
            <path
              d="M0 -214Q13 -146 82 -130Q13 -114 0 -46Q-13 -114 -82 -130Q-13 -146 0 -214"
              fill="white"
            />
          </g>
        </svg>
      </div>
    </main>
  )
}

function WorkloadsHub() {
  const { t } = useUI()
  const { can } = useAuth()
  const hasMonitor = can('monitor.read')
  const hasSettings = can('settings.read')
  const [tab, setTab] = useState<'tasks' | 'workspaces' | 'settings'>(
    hasMonitor ? 'tasks' : 'settings'
  )
  const activeTab = !hasMonitor && tab !== 'settings' ? 'settings' : tab
  return (
    <div className="grid gap-5">
      <div className="flex flex-wrap gap-2">
        {hasMonitor && (
          <>
            <Button
              variant={activeTab === 'tasks' ? 'default' : 'outline'}
              onClick={() => setTab('tasks')}
            >
              {t('后台任务', 'Background Jobs')}
            </Button>
            <Button
              variant={activeTab === 'workspaces' ? 'default' : 'outline'}
              onClick={() => setTab('workspaces')}
            >
              {t('工作区与身份', 'Workspaces')}
            </Button>
          </>
        )}
        {hasSettings && (
          <Button
            variant={activeTab === 'settings' ? 'default' : 'outline'}
            onClick={() => setTab('settings')}
          >
            {t('全局容量与清理', 'Host Limits & Cleanup')}
          </Button>
        )}
      </div>
      {activeTab === 'tasks' && hasMonitor && <Tasks />}
      {activeTab === 'workspaces' && hasMonitor && <Tenants />}
      {activeTab === 'settings' && hasSettings && <SettingsPage />}
    </div>
  )
}

function Shell({ signOut }: { signOut: () => void }) {
  const { can, cluster, session } = useAuth()
  const { t } = useUI()
  const [hash, setHash] = useState(location.hash)
  const [live, connect] = useState(false)
  const [series, sample] = useState<Array<{ time: string; running: number; queued: number }>>([])
  const { run, error } = useAction()
  const pages = usePages()
  const normalizedHash =
    hash === '#tokens' || hash === '#audit'
      ? '#spaces'
      : hash === '#tasks' || hash === '#tenants' || hash === '#settings'
        ? '#workloads'
        : hash
  const current = pages.find((p) => '#' + p.id === normalizedHash) ?? pages[0]
  const page = current?.id || ''
  const watchNodes = cluster && can('nodes.read')
  const allowed = watchNodes || can('monitor.read')
  useEffect(() => {
    const change = () => {
      setHash(location.hash)
      window.scrollTo(0, 0)
    }
    window.addEventListener('hashchange', change)
    return () => window.removeEventListener('hashchange', change)
  }, [])
  useEffect(() => {
    if (!allowed) return
    const stream = new EventSource('/admin/v1/events')
    stream.onerror = () => {
      connect(false)
      void cache.invalidateQueries({ queryKey: ['session'] })
    }
    stream.addEventListener(watchNodes ? 'cluster' : 'overview', (e) => {
      if (stream.readyState !== EventSource.OPEN) return
      if (cache.getQueryData<Session>(['session'])?.token_id !== session.token_id) return
      const value = JSON.parse((e as MessageEvent).data)
      let running = 0,
        queued = 0
      if (watchNodes) {
        const { nodes, join } = value as Cluster
        cache.setQueryData(['nodes'], { nodes })
        cache.setQueryData(['cluster/join'], join)
        for (const n of nodes) {
          running += n.running
          queued += n.queued
        }
      } else {
        const overview = value as Overview
        cache.setQueryData(['overview'], overview)
        running = overview.running
        queued = overview.queued
      }
      connect(true)
      const time = new Date().toTimeString().slice(0, 8)
      sample((old) => [...old.slice(-99), { time, running, queued }])
    })
    return () => stream.close()
  }, [watchNodes, allowed, session.token_id])
  return (
    <Navigation.Provider
      value={{
        page,
        logout: () =>
          void run(async () => {
            await request('session', 'DELETE')
            signOut()
          }),
      }}
    >
      <AuthenticatedLayout>
        <Header className="border-b border-border">
          <strong className="crumb">Admin</strong>
          <span className="crumb muted">/</span>
          <span className="current">{current?.label}</span>
          <div className="ms-auto flex items-center gap-2">
            {allowed && (
              <span className={'sync ' + (live ? 'online' : '')}>
                {live ? t('实时更新', 'Live') : t('正在连接', 'Connecting')}
              </span>
            )}
            <button
              className="icon"
              title={t('刷新', 'Refresh')}
              onClick={() => void cache.invalidateQueries()}
            >
              <RefreshCw />
            </button>
            <PreferencesBar />
          </div>
        </Header>
        <Main id="content" tabIndex={-1} className="min-w-0 sm:px-7 md:py-8">
          <Problem error={error} />
          <Suspense fallback={<Pending loading error={null} />}>
            {page === 'overview' && <Dashboard series={series} />}
            {page === 'spaces' && <Access />}
            {page === 'workloads' && <WorkloadsHub />}
            {page === 'nodes' && <Nodes />}
            {!current && (
              <Empty>
                {t('当前 Token 没有可查看的页面。', 'No views are available for this token.')}{' '}
                {session.token_id}
              </Empty>
            )}
          </Suspense>
        </Main>
      </AuthenticatedLayout>
    </Navigation.Provider>
  )
}

function App() {
  const [expired, setExpired] = useState(false)
  const [zh, language] = useState(() => localStorage.getItem('runbox.lang') !== 'en')
  const [dark, theme] = useState(() => localStorage.getItem('runbox.theme') === 'dark')
  const activeGrant = useRef<string | undefined>(undefined)
  const {
    data: session,
    error,
    isPending,
  } = useQuery({
    queryKey: ['session'],
    retry: false,
    staleTime: 30000,
    queryFn: async ({ signal }) => {
      try {
        const current = await request<Session>('session', 'GET', undefined, undefined, signal)
        if (!signal.aborted && activeGrant.current && activeGrant.current !== current.token_id) {
          cache.removeQueries({ predicate: (q) => q.queryKey[0] !== 'session' })
        }
        return current
      } catch (err) {
        if (err instanceof ApiError && err.status === 401) return null
        throw err
      }
    },
    refetchInterval: (q) => (q.state.data ? 30000 : false),
  })
  function reset(expired = false) {
    activeGrant.current = undefined
    void cache.cancelQueries({ queryKey: ['session'] })
    cache.removeQueries({ predicate: (query) => query.queryKey[0] !== 'session' })
    cache.setQueryData(['session'], null)
    setExpired(expired)
  }
  useEffect(() => {
    if (!session) return
    activeGrant.current = session.token_id
    const logout = () => reset(true)
    const timer = setTimeout(logout, Math.max(0, Date.parse(session.expires_at) - Date.now()))
    window.addEventListener('runbox-expired', logout)
    window.addEventListener('pagehide', logout)
    return () => {
      clearTimeout(timer)
      window.removeEventListener('runbox-expired', logout)
      window.removeEventListener('pagehide', logout)
    }
  }, [session])
  useEffect(() => {
    document.documentElement.lang = zh ? 'zh-CN' : 'en'
    document.documentElement.classList.toggle('dark', dark)
    document.title = 'Runbox Admin'
    localStorage.setItem('runbox.lang', zh ? 'zh' : 'en')
    localStorage.setItem('runbox.theme', dark ? 'dark' : 'light')
  }, [dark, zh])
  return (
    <Preferences.Provider
      value={{
        t: (z, e) => (zh ? z : e),
        dark,
        toggleLang: () => language(!zh),
        toggleTheme: () => theme(!dark),
      }}
    >
      {session ? (
        <User.Provider value={session}>
          <Shell key={session.token_id} signOut={() => reset()} />
        </User.Provider>
      ) : isPending ? (
        <Pending loading error={null} />
      ) : error ? (
        <div className="blank">
          <Problem error={error} />
          <Button onClick={() => location.reload()}>{zh ? '重新连接' : 'Reconnect'}</Button>
        </div>
      ) : (
        <Login
          expired={expired}
          login={(data) => {
            cache.setQueryData(['session'], data)
            setExpired(false)
          }}
        />
      )}
    </Preferences.Provider>
  )
}
createRoot(document.getElementById('root')!).render(
  <QueryClientProvider client={cache}>
    <App />
  </QueryClientProvider>
)
