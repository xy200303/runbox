import type { ReactNode } from 'react'
import { SidebarInset, SidebarProvider } from '@/components/ui/sidebar'
import { AppSidebar } from '@/components/layout/app-sidebar'
import { useUI } from '@/ui'

export function AuthenticatedLayout({ children }: { children?: ReactNode }) {
  const { t } = useUI()
  return (
    <SidebarProvider>
      <a href="#content" className="runbox-skip-link">
        {t('跳到正文', 'Skip to main content')}
      </a>
      <AppSidebar />
      <SidebarInset>{children}</SidebarInset>
    </SidebarProvider>
  )
}
