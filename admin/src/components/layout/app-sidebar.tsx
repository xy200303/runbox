import { createContext, useContext } from 'react'
import { Activity, Box, Boxes, KeyRound, Layers, LogOut } from 'lucide-react'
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
  const { can } = useAuth()
  const monitor = can('monitor.read')
  const nodes = can('nodes.read')
  return [
    { id: 'overview', label: t('运行概览', 'Overview'), icon: Activity, show: monitor || nodes },
    {
      id: 'spaces',
      label: t('业务空间与密钥', 'Spaces & Tokens'),
      icon: KeyRound,
      show: can('tokens.read') || can('tokens.write'),
    },
    {
      id: 'workloads',
      label: t('运行负载', 'Workloads'),
      icon: Layers,
      show: monitor || can('settings.read'),
    },
    { id: 'nodes', label: t('集群节点', 'Nodes'), icon: Boxes, show: nodes },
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
          <img width={32} height={32} alt="Runbox" src="./mark.svg" />
          <span className="group-data-[collapsible=icon]:hidden">Runbox</span>
        </a>
      </SidebarHeader>
      <SidebarContent>
        <SidebarGroup>
          <SidebarGroupLabel>{t('管理台', 'Console')}</SidebarGroupLabel>
          <SidebarMenu>
            {pages.map((item) => (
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
                {cluster ? t('集群主节点', 'Cluster Server') : t('单机服务', 'Server')}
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
