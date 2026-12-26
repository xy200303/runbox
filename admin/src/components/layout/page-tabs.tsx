import { useEffect, useRef, useState } from 'react'
import { ContextMenu } from '@base-ui/react/context-menu'
import { ChevronDown, X } from 'lucide-react'
import { Button } from '@/components/ui/button'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'
import type { AdminPageItem } from './app-sidebar'
import { useUI } from '@/ui'

const actionClass =
  'flex cursor-pointer items-center rounded-md px-3 py-2 outline-none select-none data-[highlighted]:bg-muted'

export function PageTabs({ pages, activeId }: { pages: AdminPageItem[]; activeId: string }) {
  const { t } = useUI()
  const ref = useRef<HTMLButtonElement>(null)
  const homeId = pages[0]?.id ?? ''
  const [visited, setVisited] = useState<string[]>(() =>
    homeId ? (activeId && activeId !== homeId ? [homeId, activeId] : [homeId]) : []
  )

  useEffect(() => {
    const allowed = new Set<string>(pages.map((p) => p.id))
    setVisited((prev) => {
      const kept = prev.filter((id) => allowed.has(id))
      if (homeId && !kept.includes(homeId)) kept.unshift(homeId)
      if (activeId && allowed.has(activeId) && !kept.includes(activeId)) kept.push(activeId)
      return kept
    })
  }, [activeId, homeId, pages])

  useEffect(() => {
    ref.current?.scrollIntoView({ block: 'nearest', inline: 'nearest' })
  }, [visited, activeId])

  if (pages.length <= 1) return null

  function selectTab(id: string) {
    if (location.hash !== '#' + id) location.hash = '#' + id
  }

  function closeTab(id: string) {
    if (id === homeId) return
    setVisited((prev) => {
      const idx = prev.indexOf(id)
      const next = prev.filter((x) => x !== id)
      if (activeId === id) {
        const fallback = next[Math.min(idx, next.length - 1)] ?? homeId
        if (fallback) location.hash = '#' + fallback
      }
      return next
    })
  }

  function keepOnly(id: string) {
    const next = id !== homeId ? [homeId, id] : [homeId]
    setVisited(next.filter(Boolean))
    selectTab(id)
  }

  function closeAll() {
    setVisited(homeId ? [homeId] : [])
    if (homeId) selectTab(homeId)
  }

  return (
    <nav
      className="flex min-w-0 shrink-0 items-center border-0 border-b border-solid border-border/80 bg-muted/25 px-2 md:px-5"
      aria-label={t('已打开标签', 'Open tabs')}
    >
      <div className="flex min-w-0 flex-1 items-center gap-1 overflow-x-auto [scrollbar-width:none]">
        {visited.map((id) => {
          const item = pages.find((p) => p.id === id)
          if (!item) return null
          const current = item.id === activeId
          const Icon = item.icon
          return (
            <ContextMenu.Root key={item.id}>
              <ContextMenu.Trigger
                render={
                  <div
                    data-active={current}
                    className="flex shrink-0 items-center border-0 border-b-2 border-solid border-transparent text-muted-foreground transition-colors hover:text-foreground data-[active=true]:border-primary data-[active=true]:font-medium data-[active=true]:text-primary"
                  />
                }
              >
                <Button
                  variant="ghost"
                  ref={current ? ref : undefined}
                  className="gap-2 rounded-none px-2.5 text-[0.8125rem] font-[inherit] text-inherit hover:bg-transparent focus-visible:ring-inset pointer-fine:min-h-9.5 [&_svg]:size-3.5"
                  aria-current={current ? 'page' : undefined}
                  onClick={() => selectTab(item.id)}
                  onKeyDown={(event) => {
                    if (
                      item.id !== homeId &&
                      (event.key === 'Delete' || event.key === 'Backspace')
                    ) {
                      event.preventDefault()
                      closeTab(item.id)
                    }
                  }}
                >
                  <Icon aria-hidden="true" />
                  {item.label}
                </Button>
                {item.id !== homeId && (
                  <Button
                    size="icon"
                    variant="ghost"
                    aria-label={t('关闭标签 ', 'Close tab ') + item.label}
                    className="rounded-md text-muted-foreground/75 hover:bg-muted hover:text-foreground pointer-fine:mr-1 pointer-fine:size-5.5"
                    onClick={() => closeTab(item.id)}
                  >
                    <X className="size-3" />
                  </Button>
                )}
              </ContextMenu.Trigger>
              <ContextMenu.Portal>
                <ContextMenu.Positioner className="z-[1150] outline-none">
                  <ContextMenu.Popup
                    data-slot="floating-content"
                    className="min-w-36 rounded-xl border border-solid border-border/90 bg-popover p-1 font-sans text-sm text-popover-foreground shadow-lg outline-none"
                  >
                    <ContextMenu.Item className={actionClass} onClick={() => keepOnly(item.id)}>
                      {t('关闭其他标签', 'Close others')}
                    </ContextMenu.Item>
                    <ContextMenu.Item className={actionClass} onClick={closeAll}>
                      {t('关闭全部标签', 'Close all')}
                    </ContextMenu.Item>
                  </ContextMenu.Popup>
                </ContextMenu.Positioner>
              </ContextMenu.Portal>
            </ContextMenu.Root>
          )
        })}
      </div>
      <DropdownMenu>
        <DropdownMenuTrigger
          render={
            <Button
              variant="ghost"
              size="icon"
              className="pointer-fine:size-8"
              aria-label={t('标签操作', 'Tab actions')}
            />
          }
        >
          <ChevronDown />
        </DropdownMenuTrigger>
        <DropdownMenuContent align="end" className="min-w-36">
          <DropdownMenuItem onClick={() => keepOnly(activeId)}>
            {t('关闭其他标签', 'Close others')}
          </DropdownMenuItem>
          <DropdownMenuItem onClick={closeAll}>{t('关闭全部标签', 'Close all')}</DropdownMenuItem>
        </DropdownMenuContent>
      </DropdownMenu>
    </nav>
  )
}
