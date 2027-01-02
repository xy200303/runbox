import { type ReactNode, useContext, useEffect, useState } from 'react'
import {
  ChevronRight,
  Languages,
  LogOut,
  Maximize,
  Minimize,
  Moon,
  RefreshCw,
  Sun,
} from 'lucide-react'
import { Navigation } from '@/components/layout/app-sidebar'
import type { AdminPageItem } from '@/components/layout/app-sidebar'
import { PaletteMenu } from '@/components/palette-menu'
import { Button } from '@/components/ui/button'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuRadioGroup,
  DropdownMenuRadioItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'
import { Select } from '@/components/ui/select'
import { SidebarTrigger, useSidebar } from '@/components/ui/sidebar'
import { cache } from '@/api'
import { useUI, useAuth, useGroupScope } from '@/ui'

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

export function AdminTopbar({
  current,
  tabs,
  allowed,
  live,
}: {
  current?: AdminPageItem
  tabs?: ReactNode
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
    <header className="flex min-h-14 shrink-0 items-center gap-1 border-0 border-b border-solid border-border bg-card px-2 max-[360px]:gap-0 max-[360px]:px-1 md:min-h-16 md:gap-4 md:px-5">
      {isMobile && <SidebarTrigger />}
      <nav
        aria-label={t('面包屑', 'Breadcrumb')}
        className={tabs ? 'sr-only' : 'flex min-w-0 flex-1 items-center gap-2'}
      >
        <span className="text-[0.8125rem] text-muted-foreground">{t('管理台', 'Admin')}</span>
        <ChevronRight className="size-3.5 text-muted-foreground" />
        <span className="truncate text-[0.8125rem] font-medium text-foreground" aria-current="page">
          {current?.label ?? 'Runbox'}
        </span>
      </nav>
      {tabs}
      <div className="ml-auto flex shrink-0 items-center md:gap-0.5 md:border-0 md:border-l md:border-solid md:border-border md:pl-3">
        {canPickGroup ? (
          <Select
            aria-label={t('业务分组', 'Business group')}
            className="mr-1 w-24 max-w-[28vw] sm:mr-1.5 sm:w-36 sm:max-w-[40vw] pointer-fine:h-8.5"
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
            <span className="mr-1.5 inline-flex items-center rounded-md border border-solid border-border bg-muted/45 px-2.5 py-1 text-xs font-medium text-foreground">
              {t('分组', 'Group')} · {boundGroups[0]}
            </span>
          )
        )}
        {allowed && (
          <span className="mr-1 hidden items-center gap-1.5 rounded-md bg-muted/60 px-2 py-1 text-xs text-muted-foreground sm:inline-flex">
            <span
              className={`size-1.75 rounded-full ${live ? 'bg-success' : 'bg-muted-foreground/60'}`}
            />
            {live ? t('实时更新', 'Live') : t('连接中', 'Connecting')}
          </span>
        )}
        <Button
          variant="ghost"
          size="icon"
          className="hidden sm:inline-flex pointer-fine:size-9"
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
            <Languages />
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
        <PaletteMenu />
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
                data-account-trigger=""
                className="ml-0.5 rounded-lg lg:ml-1.5 lg:w-auto lg:gap-2 lg:px-1.5 pointer-fine:h-10 lg:pointer-fine:w-auto"
                aria-label={roleName}
              />
            }
          >
            <span className="grid size-8 shrink-0 place-items-center rounded-full bg-accent text-[0.8125rem] font-semibold text-primary ring-1 ring-primary/15">
              R
            </span>
            <span className="hidden max-w-32 shrink-0 text-start leading-tight lg:grid">
              <span className="truncate text-[0.8125rem] font-semibold text-foreground">
                {roleName}
              </span>
              <span className="mt-0.5 truncate font-mono text-xs text-muted-foreground">
                v{session.version.replace(/^v/, '')}
              </span>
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
