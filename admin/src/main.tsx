import { useContext, useEffect, useState, lazy, Suspense, useRef } from 'react'
import { createRoot } from 'react-dom/client'
import { QueryClientProvider, useQuery } from '@tanstack/react-query'
import {
  ChevronRight,
  Globe,
  LoaderCircle,
  LogOut,
  Maximize,
  Minimize,
  Moon,
  RefreshCw,
  Sun,
} from 'lucide-react'
import { Toaster, toast } from 'sonner'
import { AuthenticatedLayout } from './components/layout/authenticated-layout'
import { Navigation, usePages } from './components/layout/app-sidebar'
import type { AdminPageItem } from './components/layout/app-sidebar'
import { PageTabs } from './components/layout/page-tabs'
import { PasswordInput } from './components/modals'
import { Button } from './components/ui/button'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuRadioGroup,
  DropdownMenuRadioItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from './components/ui/dropdown-menu'
import { Select } from './components/ui/select'
import { SidebarTrigger, useSidebar } from './components/ui/sidebar'
import { Tabs, TabsContent, TabsList, TabsTrigger } from './components/ui/tabs'
import { ApiError, cache, request, useAdmin } from './api'
import {
  AuthControls,
  Brand,
  Empty,
  GroupScope,
  Preferences,
  Problem,
  User,
  useUI,
  useAuth,
  useGroupScope,
  useAction,
  Pending,
} from './ui'
import type { Cluster, Group, Overview, Session } from './types'
import { Access } from './access'
import { SettingsPage } from './settings'
import { Tenants, Tasks } from './workloads'
import { Nodes } from './nodes'
import '@fontsource/ibm-plex-mono/latin-400.css'
import './styles/index.css'
import './styles/runbox.css'

const Dashboard = lazy(() => import('./dashboard'))

function Horizon() {
  return (
    <svg
      className="auth-horizon"
      viewBox="0 0 640 470"
      preserveAspectRatio="none"
      fill="none"
      aria-hidden="true"
    >
      <defs>
        <linearGradient id="crest" x1="0" y1="0" x2="1" y2=".1">
          <stop stopColor="currentColor" stopOpacity=".28" />
          <stop offset=".56" stopColor="currentColor" />
          <stop offset="1" stopColor="currentColor" stopOpacity=".6" />
        </linearGradient>
        <path
          id="spark"
          d="M0 -30 C4 -8 7 -5 25 0 C7 5 4 8 0 30 C-4 8 -7 5 -25 0 C-7 -5 -4 -8 0 -30Z"
        />
      </defs>
      <g fill="currentColor">
        <use href="#spark" transform="translate(372 105)" />
        <use href="#spark" transform="translate(413 74) scale(.39)" opacity=".7" />
        <use href="#spark" transform="translate(338 142) scale(.29)" opacity=".8" />
      </g>
      <g stroke="url(#crest)" strokeWidth="1.1">
        {Array.from({ length: 52 }, (_, i) => (
          <path
            key={i}
            opacity={0.85 - i * 0.012}
            d={
              'M-10 ' +
              (155 + i * 6) +
              ' C180 ' +
              (115 + i * 4) +
              ' 230 ' +
              (430 - i * 2) +
              ' 430 ' +
              (215 + i * 4) +
              ' S680 ' +
              (110 + i * 8) +
              ' 730 ' +
              (135 + i * 6)
            }
          />
        ))}
      </g>
      <g stroke="currentColor" strokeWidth="1" opacity=".32">
        {Array.from({ length: 32 }, (_, i) => (
          <path
            key={i}
            d={
              'M-10 ' +
              (296 + i * 6) +
              ' Q170 ' +
              (44 + i * 11) +
              ' 356 ' +
              (227 + i * 6) +
              ' T680 ' +
              (175 + i * 8)
            }
          />
        ))}
      </g>
    </svg>
  )
}

function Login({ login, expired }: { login: (s: Session) => void; expired: boolean }) {
  const { t } = useUI()
  const { pending, run } = useAction()
  useEffect(() => {
    if (expired) {
      toast.info(t('会话已过期，请重新登录。', 'Session expired. Please sign in again.'))
    }
  }, [expired, t])
  return (
    <div className="auth-shell">
      <header className="auth-header">
        <Brand />
        <AuthControls />
      </header>
      <aside className="auth-cover" aria-hidden="true">
        <div className="auth-intro">
          <p>{t('隔离执行，即时响应', 'Isolated execution')}</p>
          <span>
            {t(
              '统一管理工作区、容器池与执行节点。',
              'Manage workspaces, container pools, and worker nodes.'
            )}
          </span>
        </div>
        <Horizon />
      </aside>
      <main className="auth-main">
        <div className="w-full min-w-0 max-w-[376px]">
          <div className="mb-6">
            <h1 className="m-0 text-[1.625rem] leading-[1.24] font-semibold tracking-[-0.025em] sm:text-[1.75rem]">
              {t('登录 Runbox 管理台', 'Sign in to Runbox Admin')}
            </h1>
            <p className="mt-2 mb-0 text-sm leading-relaxed text-muted-foreground">
              {t('输入访问令牌继续。', 'Enter your access token to continue.')}
            </p>
          </div>
          <form
            autoComplete="off"
            className="grid w-full gap-4.5"
            onSubmit={(event) => {
              event.preventDefault()
              const field = event.currentTarget.elements.namedItem('credential') as HTMLInputElement
              const value = field.value.trim()
              field.value = ''
              if (value)
                void run(async () =>
                  login(await request<Session>('session', 'POST', undefined, value))
                )
            }}
          >
            <div className="grid w-full min-w-0 gap-1.5">
              <label
                htmlFor="credential"
                className="text-[0.84375rem] leading-5 font-medium text-foreground/92"
              >
                {t('访问令牌', 'Access token')}
              </label>
              <PasswordInput
                id="credential"
                name="credential"
                autoComplete="off"
                spellCheck={false}
                disabled={pending}
                required
                className="h-11 w-full rounded-xl px-3.5 pointer-fine:h-10.5"
                placeholder={t('请输入 RUNBOX_TOKEN', 'Enter RUNBOX_TOKEN')}
              />
            </div>
            <Button
              type="submit"
              className="mt-1.5 h-11 w-full rounded-xl text-[0.90625rem] font-medium pointer-fine:h-10.5 pointer-fine:min-h-10.5"
              disabled={pending}
              aria-busy={pending}
            >
              {pending && <LoaderCircle className="motion-safe:animate-spin" aria-hidden="true" />}
              {t('登录', 'Sign in')}
            </Button>
          </form>
        </div>
      </main>
    </div>
  )
}

function WorkloadsHub({ hash }: { hash: string }) {
  const { t } = useUI()
  const { can } = useAuth()
  const hasMonitor = can('monitor.read')
  const hasSettings = can('settings.read')
  const tabFromHash =
    hash === '#settings' && hasSettings
      ? 'settings'
      : hash === '#tenants' && hasMonitor
        ? 'workspaces'
        : hash === '#tasks' && hasMonitor
          ? 'tasks'
          : null
  const [tab, setTab] = useState<string>(tabFromHash ?? (hasMonitor ? 'tasks' : 'settings'))
  useEffect(() => {
    if (tabFromHash) setTab(tabFromHash)
  }, [tabFromHash])

  const activeTab = !hasMonitor && tab !== 'settings' ? 'settings' : tab
  if (!hasMonitor && hasSettings) {
    return <SettingsPage />
  }

  return (
    <Tabs value={activeTab} onValueChange={setTab} className="grid min-w-0 grid-cols-1 gap-4">
      <TabsList aria-label={t('运行负载', 'Workloads')}>
        {hasMonitor && (
          <>
            <TabsTrigger value="tasks">{t('后台任务', 'Background Jobs')}</TabsTrigger>
            <TabsTrigger value="workspaces">{t('工作区与身份', 'Workspaces')}</TabsTrigger>
          </>
        )}
        {hasSettings && (
          <TabsTrigger value="settings">{t('全局容量与清理', 'Host Limits & Cleanup')}</TabsTrigger>
        )}
      </TabsList>
      {hasMonitor && activeTab === 'tasks' && (
        <TabsContent value="tasks">
          <Tasks />
        </TabsContent>
      )}
      {hasMonitor && activeTab === 'workspaces' && (
        <TabsContent value="workspaces">
          <Tenants />
        </TabsContent>
      )}
      {hasSettings && activeTab === 'settings' && (
        <TabsContent value="settings">
          <SettingsPage />
        </TabsContent>
      )}
    </Tabs>
  )
}

function tokenRoleText(
  role: string | undefined,
  cluster: boolean,
  t: (z: string, e: string) => string
) {
  switch (role) {
    case 'superadmin':
      return t('超级管理员', 'Superadmin')
    case 'group_admin':
      return t('分组管理员', 'Group Admin')
    case 'group_viewer':
      return t('只读观察员', 'Group Viewer')
    case 'group_runner':
      return t('接口令牌', 'Group Runner')
    default:
      return cluster ? t('集群主节点', 'Cluster Primary') : t('单机实例', 'Single Server')
  }
}

function AdminTopbar({
  current,
  allowed,
  live,
}: {
  current?: AdminPageItem
  allowed: boolean
  live: boolean
}) {
  const { isMobile } = useSidebar()
  const { t, zh, dark, setLang, toggleTheme } = useUI()
  const { session, cluster } = useAuth()
  const { group, setGroup, groups, isSuperadmin } = useGroupScope()
  const { logout } = useContext(Navigation)
  const [fullscreen, setFullscreen] = useState(false)

  useEffect(() => {
    const update = () => setFullscreen(Boolean(document.fullscreenElement))
    document.addEventListener('fullscreenchange', update)
    return () => document.removeEventListener('fullscreenchange', update)
  }, [])

  const roleName = tokenRoleText(session.token_role, cluster, t)
  const boundGroups = (session.groups ?? []).filter((g) => g && g !== '*')
  const selectableGroups = groups.length > 0 ? groups.map((g) => g.name) : boundGroups
  const canPickGroup = isSuperadmin || selectableGroups.length > 1

  return (
    <header className="flex min-h-14 shrink-0 items-center gap-2 border-0 border-b border-solid border-border/65 bg-background/90 px-2 backdrop-blur-sm md:gap-3 md:px-5">
      {isMobile && <SidebarTrigger />}
      <nav
        aria-label={t('面包屑', 'Breadcrumb')}
        className="hidden min-w-0 flex-1 items-center gap-2 md:flex"
      >
        <span className="text-[0.8125rem] text-muted-foreground">{t('管理台', 'Console')}</span>
        <ChevronRight className="size-3.5 text-muted-foreground" />
        <span className="truncate text-[0.8125rem] font-medium text-foreground" aria-current="page">
          {current?.label ?? 'Runbox'}
        </span>
      </nav>
      <div className="ms-auto flex shrink-0 items-center gap-1">
        {canPickGroup ? (
          <Select
            aria-label={t('业务分组', 'Business group')}
            className="mr-1 w-40 max-w-[44vw] pointer-fine:h-8.5"
            value={group ?? '*'}
            onValueChange={(val) => setGroup(val === '*' ? undefined : val)}
            options={[
              { value: '*', label: t('全部分组', 'All groups') },
              ...selectableGroups.map((name) => ({
                value: name,
                label: `${t('分组', 'Group')}: ${name}`,
              })),
            ]}
          />
        ) : (
          boundGroups.length === 1 && (
            <span className="mr-1 inline-flex items-center rounded-lg border border-solid border-border/80 bg-muted/45 px-2.5 py-1 text-xs font-medium text-foreground">
              {t('分组', 'Group')} · {boundGroups[0]}
            </span>
          )
        )}
        {allowed && (
          <span className="mr-1 hidden items-center gap-1.5 rounded-full border border-solid border-border/80 bg-muted/50 px-2.5 py-1 text-xs text-muted-foreground sm:inline-flex">
            <span
              className={`size-1.75 rounded-full ${live ? 'bg-success' : 'bg-muted-foreground/60'}`}
            />
            {live ? t('实时更新', 'Live') : t('连接中', 'Connecting')}
          </span>
        )}
        <Button
          variant="ghost"
          size="icon"
          className="pointer-fine:size-9"
          title={t('刷新数据', 'Refresh data')}
          aria-label={t('刷新数据', 'Refresh data')}
          onClick={() => void cache.invalidateQueries()}
        >
          <RefreshCw />
        </Button>
        <DropdownMenu>
          <DropdownMenuTrigger
            render={
              <Button
                size="icon"
                variant="ghost"
                className="pointer-fine:size-9"
                title={t('Switch to English', '切换到中文')}
                aria-label={t('Switch to English', '切换到中文')}
              />
            }
          >
            <Globe />
          </DropdownMenuTrigger>
          <DropdownMenuContent align="end" className="min-w-36">
            <DropdownMenuRadioGroup
              value={zh ? 'zh' : 'en'}
              onValueChange={(val) => setLang(val === 'zh')}
            >
              <DropdownMenuRadioItem value="zh">简体中文</DropdownMenuRadioItem>
              <DropdownMenuRadioItem value="en">English</DropdownMenuRadioItem>
            </DropdownMenuRadioGroup>
          </DropdownMenuContent>
        </DropdownMenu>
        <Button
          variant="ghost"
          size="icon"
          className="pointer-fine:size-9"
          onClick={toggleTheme}
          title={dark ? t('浅色模式', 'Light mode') : t('深色模式', 'Dark mode')}
          aria-label={dark ? t('浅色模式', 'Light mode') : t('深色模式', 'Dark mode')}
        >
          {dark ? <Sun /> : <Moon />}
        </Button>
        {!isMobile && typeof document !== 'undefined' && document.fullscreenEnabled && (
          <Button
            variant="ghost"
            size="icon"
            className="hidden md:inline-flex pointer-fine:size-9"
            title={fullscreen ? t('退出全屏', 'Exit fullscreen') : t('全屏', 'Fullscreen')}
            aria-label={fullscreen ? t('退出全屏', 'Exit fullscreen') : t('全屏', 'Fullscreen')}
            onClick={() => {
              if (document.fullscreenElement) void document.exitFullscreen().catch(() => {})
              else void document.documentElement.requestFullscreen().catch(() => {})
            }}
          >
            {fullscreen ? <Minimize /> : <Maximize />}
          </Button>
        )}
        <DropdownMenu>
          <DropdownMenuTrigger
            render={
              <Button
                variant="ghost"
                size="icon"
                className="ml-1 rounded-full pointer-fine:size-9"
                aria-label={roleName}
              />
            }
          >
            <span className="grid size-8 shrink-0 place-items-center rounded-full bg-accent text-[0.8125rem] font-semibold text-primary ring-1 ring-primary/15">
              R
            </span>
          </DropdownMenuTrigger>
          <DropdownMenuContent align="end" className="min-w-56 max-w-72 rounded-2xl p-1.5">
            <div className="flex items-center gap-2.5 px-2.5 py-2">
              <span className="grid size-9 shrink-0 place-items-center rounded-full bg-accent text-sm font-semibold text-primary ring-1 ring-primary/15">
                R
              </span>
              <div className="min-w-0 flex-1">
                <div className="truncate text-sm font-semibold text-foreground">{roleName}</div>
                <div className="mt-0.5 truncate font-mono text-xs text-muted-foreground">
                  {session.token_preview || session.token_id}
                </div>
                <div className="mt-0.5 truncate text-xs text-muted-foreground tabular-nums">
                  Runbox v{session.version.replace(/^v/, '')}
                </div>
              </div>
            </div>
            <DropdownMenuSeparator className="mx-1.5" />
            <DropdownMenuItem
              className="gap-3 text-destructive data-[highlighted]:bg-destructive/10 pointer-fine:min-h-9"
              onClick={logout}
            >
              <LogOut aria-hidden="true" />
              {t('退出会话', 'End session')}
            </DropdownMenuItem>
          </DropdownMenuContent>
        </DropdownMenu>
      </div>
    </header>
  )
}

function Shell({ signOut }: { signOut: () => void }) {
  const { can, cluster, session, isSuperadmin } = useAuth()
  const { t } = useUI()
  const [hash, setHash] = useState(location.hash)
  const [selectedGroup, setSelectedGroup] = useState<string | undefined>(undefined)
  const [live, connect] = useState(false)
  const [series, sample] = useState<Array<{ time: string; running: number; queued: number }>>([])
  const { run } = useAction()
  const groupsQuery = useAdmin<{ groups: Group[] }>('groups', can('groups.read'), 30000)
  const groups = groupsQuery.data?.groups ?? []
  const pages = usePages()
  const normalizedHash =
    hash === '#groups' || hash === '#tokens' || hash === '#audit'
      ? '#spaces'
      : hash === '#tasks' || hash === '#tenants' || hash === '#settings'
        ? '#workloads'
        : hash
  const current = pages.find((p) => '#' + p.id === normalizedHash) ?? pages[0]
  const page = current?.id || ''
  const watchNodes = cluster && can('nodes.read') && !selectedGroup
  const allowed = watchNodes || can('monitor.read')

  useEffect(() => {
    if (selectedGroup && groups.length > 0 && !groups.some((g) => g.name === selectedGroup)) {
      setSelectedGroup(undefined)
    }
  }, [groups, selectedGroup])

  useEffect(() => {
    sample([])
  }, [selectedGroup])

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
    const querySuffix =
      !watchNodes && selectedGroup ? '?group=' + encodeURIComponent(selectedGroup) : ''
    const stream = new EventSource('/admin/v1/events' + querySuffix)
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
        cache.setQueryData(['overview' + querySuffix], overview)
        running = overview.running
        queued = overview.queued
      }
      connect(true)
      const time = new Date().toTimeString().slice(0, 8)
      sample((old) => [...old.slice(-99), { time, running, queued }])
    })
    return () => stream.close()
  }, [watchNodes, allowed, session.token_id, selectedGroup])

  return (
    <GroupScope.Provider
      value={{
        group: selectedGroup,
        setGroup: setSelectedGroup,
        groups,
        isSuperadmin,
      }}
    >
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
          <AdminTopbar current={current} allowed={allowed} live={live} />
          <PageTabs pages={pages} activeId={page} />
          <main
            id="content"
            tabIndex={-1}
            className="min-h-0 flex-1 overflow-auto overscroll-contain bg-sidebar p-3 outline-none md:p-5 xl:p-6"
          >
            <div className="grid min-w-0 grid-cols-1 gap-4">
              <Suspense fallback={<Pending loading error={null} />}>
                {page === 'overview' && <Dashboard series={series} />}
                {page === 'spaces' && <Access hash={hash} />}
                {page === 'workloads' && <WorkloadsHub hash={hash} />}
                {page === 'nodes' && <Nodes />}
                {!current && (
                  <section className="rounded-2xl border border-solid border-border/85 bg-card p-6">
                    <Empty>
                      {t('当前令牌无可访问页面。', 'No views available.')} {session.token_id}
                    </Empty>
                  </section>
                )}
              </Suspense>
            </div>
          </main>
        </AuthenticatedLayout>
      </Navigation.Provider>
    </GroupScope.Provider>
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
    if (dark) document.documentElement.setAttribute('data-theme', 'dark')
    else document.documentElement.removeAttribute('data-theme')
    document.title = 'Runbox Admin'
    localStorage.setItem('runbox.lang', zh ? 'zh' : 'en')
    localStorage.setItem('runbox.theme', dark ? 'dark' : 'light')
  }, [dark, zh])
  return (
    <Preferences.Provider
      value={{
        t: (z, e) => (zh ? z : e),
        zh,
        dark,
        toggleLang: () => language(!zh),
        setLang: (nextZh) => language(nextZh),
        toggleTheme: () => theme(!dark),
      }}
    >
      <Toaster
        position="top-center"
        visibleToasts={1}
        duration={2400}
        mobileOffset={{ top: 64 }}
        theme={dark ? 'dark' : 'light'}
      />
      {session ? (
        <User.Provider value={session}>
          <Shell key={session.token_id} signOut={() => reset()} />
        </User.Provider>
      ) : isPending ? (
        <div className="entry-state">
          <Pending loading error={null} />
        </div>
      ) : error ? (
        <div className="entry-state">
          <div className="grid max-w-md gap-4">
            <Problem error={error} />
            <Button onClick={() => location.reload()}>{zh ? '重新连接' : 'Reconnect'}</Button>
          </div>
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
