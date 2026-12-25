import { createContext, useContext } from 'react'
import {
  Activity,
  Box,
  Boxes,
  ClipboardList,
  KeyRound,
  Layers,
  ListChecks,
  LogOut,
  SlidersHorizontal,
} from 'lucide-react'
import { useLayout } from '@/context/layout-provider'
import {
  Sidebar,
  SidebarContent,
  SidebarFooter,
  SidebarGroup,
  SidebarGroupLabel,
  SidebarHeader,
  SidebarMenu,
  SidebarMenuButton,
  SidebarMenuItem,
  SidebarRail,
  useSidebar,
} from '@/components/ui/sidebar'
import { useAuth, useUI } from '@/ui'

export const Navigation = createContext({ page: '', logout: () => {} })

export function usePages() {
  const { t } = useUI()
  const { cluster, can } = useAuth()
  const monitor = can('monitor.read')
  const nodes = cluster && can('nodes.read')
  return [
    { id: 'overview', label: t('运行概览', 'Overview'), icon: Activity, show: monitor || nodes },
    { id: 'nodes', label: t('节点', 'Nodes'), icon: Boxes, show: nodes },
    { id: 'tenants', label: t('租户与身份', 'Workspaces'), icon: Layers, show: monitor },
    { id: 'tasks', label: t('后台任务', 'Jobs'), icon: ListChecks, show: monitor },
    {
      id: 'settings',
      label: t('资源配置', 'Resource settings'),
      icon: SlidersHorizontal,
      show: can('settings.read') || (can('policies.write') && !monitor),
    },
    {
      id: 'tokens',
      label: t('访问令牌', 'Tokens'),
      icon: KeyRound,
      show: can('tokens.read') || can('tokens.write'),
    },
    {
      id: 'audit',
      label: t('审计日志', 'Audit log'),
      icon: ClipboardList,
      show: can('audit.read'),
    },
  ].filter((x) => x.show)
}

export function AppSidebar() {
  const { collapsible, variant } = useLayout()
  const { setOpenMobile } = useSidebar()
  const { t } = useUI()
  const { page, logout } = useContext(Navigation)
  const { session, cluster } = useAuth()
  const pages = usePages()
  return (
    <Sidebar collapsible={collapsible} variant={variant}>
      <SidebarHeader>
        <a
          href="#"
          className="brand px-2 py-3 group-data-[collapsible=icon]:px-0"
          onClick={() => setOpenMobile(false)}
        >
          <img width={32} height={32} alt="Runbox" src="/mark.svg" />
          <span className="group-data-[collapsible=icon]:hidden">Runbox</span>
        </a>
      </SidebarHeader>
      <SidebarContent>
        {[t('工作负载', 'Workloads'), t('管理', 'Administration')].map((title, i) => {
          const items = pages.filter(
            (p) => Number(['settings', 'tokens', 'audit'].includes(p.id)) === i
          )
          return items.length ? (
            <SidebarGroup key={i}>
              <SidebarGroupLabel>{title}</SidebarGroupLabel>
              <SidebarMenu>
                {items.map((item) => (
                  <SidebarMenuItem key={item.id}>
                    <SidebarMenuButton
                      asChild
                      tooltip={item.label}
                      isActive={item.id === page}
                      className="h-10"
                    >
                      <a
                        href={'#' + item.id}
                        aria-current={item.id === page ? 'page' : undefined}
                        onClick={() => setOpenMobile(false)}
                      >
                        <item.icon />
                        <span>{item.label}</span>
                      </a>
                    </SidebarMenuButton>
                  </SidebarMenuItem>
                ))}
              </SidebarMenu>
            </SidebarGroup>
          ) : null
        })}
      </SidebarContent>
      <SidebarFooter>
        <SidebarMenu>
          <SidebarMenuItem>
            <SidebarMenuButton tooltip={t('退出登录', 'Sign out')} onClick={logout}>
              <LogOut />
              {t('退出登录', 'Sign out')}
            </SidebarMenuButton>
          </SidebarMenuItem>
          <SidebarMenuItem className="deployment">
            <Box />
            <div className="group-data-[collapsible=icon]:hidden">
              <strong>
                {session.role === 'primary'
                  ? 'Primary'
                  : cluster
                    ? 'Controller'
                    : t('单机实例', 'Standalone')}
              </strong>
              <p className="muted">Runbox {session.version}</p>
            </div>
          </SidebarMenuItem>
        </SidebarMenu>
      </SidebarFooter>
      <SidebarRail />
    </Sidebar>
  )
}
