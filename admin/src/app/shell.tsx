import { useEffect, useState, lazy, Suspense } from 'react'
import { AuthenticatedLayout } from '@/components/layout/authenticated-layout'
import { Navigation, usePages } from '@/components/layout/app-sidebar'
import { PageTabs } from '@/components/layout/page-tabs'
import { Sandboxes, TaskPage } from '@/features/monitoring/operations'
import { cache, request, useAdmin } from '@/api'
import { Empty, GroupScope, useUI, useAuth, useAction, Pending } from '@/ui'
import type { Cluster, Group, Overview, Session } from '@/types'
import { Access } from '@/features/access/access'
import { SettingsPage } from '@/features/settings/settings'
import { Tenants } from '@/features/monitoring/workloads'
import { Nodes } from '@/features/cluster/nodes'
import { AdminTopbar } from './topbar'

const Dashboard = lazy(() => import('@/features/monitoring/dashboard'))

export function Shell({ signOut }: { signOut: () => void }) {
  const { can, cluster, session, isSuperadmin } = useAuth()
  const { t } = useUI()
  const [hash, setHash] = useState(location.hash)
  const [selectedGroup, setSelectedGroup] = useState<string | undefined>(undefined)
  const [live, connect] = useState(false)
  const [range, setRange] = useState('24h')
  const [series, sample] = useState<Array<{ time: string; running: number; queued: number }>>([])
  const { run } = useAction()
  const groupsQuery = useAdmin<{ groups: Group[] }>('groups', can('groups.read'), 30000)
  const groups = groupsQuery.data?.groups ?? []
  const pages = usePages()
  const normalizedHash =
    hash === '#groups' || hash === '#tokens'
      ? '#spaces'
      : hash === '#workloads' || hash === '#failures' || hash === '#history'
        ? '#tasks'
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
    connect(false)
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

  const tabs = pages.length > 1 ? <PageTabs pages={pages} activeId={page} /> : undefined

  return (
    <GroupScope.Provider
      value={{
        group: selectedGroup,
        setGroup: setSelectedGroup,
        range,
        setRange,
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
          <AdminTopbar current={current} tabs={tabs} allowed={allowed} live={live} />
          <main
            id="content"
            tabIndex={-1}
            className="min-h-0 flex-1 overflow-auto overscroll-contain bg-background p-4 outline-none [scrollbar-gutter:stable] md:px-6 md:py-5 xl:px-8"
          >
            <div className="grid min-w-0 grid-cols-1 gap-5">
              <Suspense fallback={<Pending loading error={null} />}>
                {page === 'overview' && <Dashboard series={series} />}
                {page === 'spaces' && <Access hash={hash} />}
                {page === 'sandboxes' && <Sandboxes />}
                {page === 'tenants' && <Tenants key={selectedGroup} />}
                {page === 'tasks' && <TaskPage key={hash + selectedGroup} />}
                {page === 'settings' && <SettingsPage />}
                {page === 'audit' && <Access key="audit" hash="#audit" />}
                {page === 'nodes' && <Nodes />}
                {!current && (
                  <section className="ui-panel p-6">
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
