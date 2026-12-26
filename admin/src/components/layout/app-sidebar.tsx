import { createContext, useContext } from 'react'
import type { LucideIcon } from 'lucide-react'
import { Gauge, IdCard, Layers, LogOut, Network } from 'lucide-react'
import { cn } from '@/lib/utils'
import {
  Sidebar,
  SidebarContent,
  SidebarFooter,
  SidebarGroup,
  SidebarHeader,
  SidebarMenu,
  SidebarMenuButton,
  SidebarMenuItem,
  SidebarRail,
  SidebarSeparator,
  SidebarTrigger,
  useSidebar,
} from '@/components/ui/sidebar'
import { Tooltip, TooltipContent, TooltipTrigger } from '@/components/ui/tooltip'
import { useAuth, useUI } from '@/ui'

export interface AdminPageItem {
  id: 'overview' | 'spaces' | 'workloads' | 'nodes'
  label: string
  icon: LucideIcon
  show: boolean
}

export const Navigation = createContext({ page: '', logout: () => {} })

export function usePages(): AdminPageItem[] {
  const { t } = useUI()
  const { can } = useAuth()
  const monitor = can('monitor.read')
  const nodes = can('nodes.read')
  return (
    [
      { id: 'overview', label: t('运行概览', 'Overview'), icon: Gauge, show: monitor || nodes },
      {
        id: 'spaces',
        label: t('分组与令牌', 'Groups & Tokens'),
        icon: IdCard,
        show: can('groups.read') || can('tokens.read') || can('tokens.write') || can('audit.read'),
      },
      {
        id: 'workloads',
        label: t('运行负载', 'Workloads'),
        icon: Layers,
        show: monitor || can('settings.read'),
      },
      { id: 'nodes', label: t('集群节点', 'Nodes'), icon: Network, show: nodes },
    ] satisfies AdminPageItem[]
  ).filter((x) => x.show)
}

export function AppSidebar() {
  const { isMobile, state, setOpenMobile } = useSidebar()
  const { t } = useUI()
  const { page, logout } = useContext(Navigation)
  const pages = usePages()
  const collapsed = !isMobile && state === 'collapsed'
  const homeHash = pages[0] ? '#' + pages[0].id : '#'

  return (
    <Sidebar collapsible="icon">
      <SidebarHeader>
        {collapsed ? (
          <div className="flex h-12 items-center justify-center">
            <Tooltip>
              <TooltipTrigger
                render={
                  <SidebarTrigger
                    className="size-8 text-sidebar-foreground hover:bg-sidebar-accent hover:text-sidebar-accent-foreground"
                    aria-label={t('展开侧边栏', 'Expand sidebar')}
                  />
                }
              />
              <TooltipContent side="right" align="center">
                {t('展开侧边栏', 'Expand sidebar')}
              </TooltipContent>
            </Tooltip>
          </div>
        ) : (
          <div className="flex h-12 items-center justify-between gap-1">
            <a
              href={homeHash}
              aria-label="Runbox"
              onClick={() => setOpenMobile(false)}
              className={cn(
                'flex min-w-0 flex-1 items-center gap-2.5 rounded-lg px-2 py-1.5 text-sidebar-foreground no-underline outline-hidden ring-sidebar-ring transition-colors hover:bg-sidebar-accent focus-visible:ring-2',
                isMobile && 'me-9'
              )}
            >
              <div className="flex size-7 shrink-0 items-center justify-center">
                <img width={26} height={26} alt="" src="./mark.svg" />
              </div>
              <span className="truncate text-base font-bold tracking-tight text-foreground">
                Runbox
              </span>
            </a>
            {!isMobile && (
              <Tooltip>
                <TooltipTrigger
                  render={
                    <SidebarTrigger
                      className="shrink-0 text-muted-foreground hover:bg-sidebar-accent hover:text-sidebar-foreground"
                      aria-label={t('收起侧边栏', 'Collapse sidebar')}
                    />
                  }
                />
                <TooltipContent side="right" align="center">
                  {t('收起侧边栏', 'Collapse sidebar')}
                </TooltipContent>
              </Tooltip>
            )}
          </div>
        )}
      </SidebarHeader>

      <SidebarContent>
        <SidebarGroup>
          <nav aria-label="Runbox Admin">
            <SidebarMenu>
              {pages.map((item) => (
                <SidebarMenuItem key={item.id}>
                  <SidebarMenuButton
                    render={
                      <a
                        href={'#' + item.id}
                        aria-current={item.id === page ? 'page' : undefined}
                        onClick={() => setOpenMobile(false)}
                      />
                    }
                    tooltip={item.label}
                    isActive={item.id === page}
                  >
                    <item.icon />
                    <span>{item.label}</span>
                  </SidebarMenuButton>
                </SidebarMenuItem>
              ))}
            </SidebarMenu>
          </nav>
        </SidebarGroup>
      </SidebarContent>

      <SidebarSeparator />
      <SidebarFooter>
        <SidebarMenu>
          <SidebarMenuItem>
            <SidebarMenuButton tooltip={t('退出登录', 'Sign out')} onClick={logout}>
              <LogOut />
              <span>{t('退出登录', 'Sign out')}</span>
            </SidebarMenuButton>
          </SidebarMenuItem>
        </SidebarMenu>
      </SidebarFooter>
      <SidebarRail />
    </Sidebar>
  )
}
