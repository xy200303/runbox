import { useEffect, useRef, useState } from 'react'
import { ContextMenu } from '@base-ui/react/context-menu'
import { Check, ChevronDown, X } from 'lucide-react'
import { Button } from '@/components/ui/button'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'
import { useSidebar } from '@/components/ui/sidebar'
import type { AdminPageItem } from './app-sidebar'
import { useUI } from '@/ui'

const actionClass =
  'flex cursor-pointer items-center rounded-md px-3 py-2 outline-none select-none data-[highlighted]:bg-muted'

export function PageTabs({ pages, activeId }: { pages: AdminPageItem[]; activeId: string }) {
  const { t } = useUI()
  const { isMobile } = useSidebar()
  const ref = useRef<HTMLButtonElement>(null)
  const focusOnClose = useRef(false)
  const homeId = pages[0]?.id ?? ''
  const activeItem = pages.find((p) => p.id === activeId) ?? pages[0]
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
    if (focusOnClose.current && ref.current) {
      ref.current.focus({ preventScroll: true })
      focusOnClose.current = false
    }
    if (!isMobile)
      ref.current?.parentElement?.scrollIntoView({ block: 'nearest', inline: 'nearest' })
  }, [visited, activeId, isMobile])

  if (pages.length <= 1) return null

  function selectTab(id: string) {
    if (location.hash !== '#' + id) location.hash = '#' + id
  }

  function closeTab(id: string) {
    if (id === homeId) return
    focusOnClose.current = true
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

  const openItems = visited
    .map((id) => pages.find((p) => p.id === id))
    .filter((item): item is AdminPageItem => Boolean(item))

  return (
    <nav
      className="flex min-w-0 flex-1 items-center gap-1 bg-card py-1"
      aria-label={t('已打开标签', 'Open tabs')}
    >
      <div
        className={
          isMobile
            ? 'hidden'
            : 'flex min-w-0 flex-1 items-center gap-1 overflow-x-auto py-0.5 [scrollbar-width:none] [&::-webkit-scrollbar]:hidden'
        }
      >
        {!isMobile &&
          openItems.map((item) => {
            const current = item.id === activeId
            const Icon = item.icon
            return (
              <ContextMenu.Root key={item.id}>
                <ContextMenu.Trigger
                  render={
                    <div
                      data-active={current}
                      title={item.label}
                      className="flex max-w-full shrink-0 items-center rounded-lg text-muted-foreground transition-colors hover:bg-muted/70 hover:text-foreground data-[active=true]:bg-muted data-[active=true]:font-medium data-[active=true]:text-foreground"
                    />
                  }
                >
                  <Button
                    variant="ghost"
                    ref={current ? ref : undefined}
                    className="min-w-0 max-w-52 shrink gap-2 px-2.5 text-sm [font-weight:inherit] text-inherit hover:bg-transparent hover:text-inherit focus-visible:ring-inset active:scale-100 pointer-fine:min-h-9 [&_svg]:size-4"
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
                    <span className="truncate">{item.label}</span>
                  </Button>
                  {item.id !== homeId && (
                    <Button
                      size="icon"
                      variant="ghost"
                      aria-label={t('关闭标签 ', 'Close tab ') + item.label}
                      className="rounded-md text-muted-foreground hover:bg-background hover:text-foreground focus-visible:ring-inset pointer-fine:mr-1 pointer-fine:size-6"
                      onClick={() => closeTab(item.id)}
                    >
                      <X className="size-3.5" />
                    </Button>
                  )}
                </ContextMenu.Trigger>
                <ContextMenu.Portal>
                  <ContextMenu.Positioner className="outline-none">
                    <ContextMenu.Popup
                      data-slot="floating-content"
                      className="max-h-[var(--available-height)] min-w-36 overflow-y-auto overscroll-contain rounded-xl border border-solid border-border/90 bg-popover p-1 font-sans text-sm text-popover-foreground shadow-floating outline-none"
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
              size={isMobile ? 'default' : 'icon'}
              ref={isMobile ? ref : undefined}
              className={
                isMobile ? 'min-w-0 max-w-full gap-1 px-1.5 text-foreground' : 'pointer-fine:size-8'
              }
              aria-label={
                isMobile && activeItem
                  ? activeItem.label + ' · ' + t('标签操作', 'Tab actions')
                  : t('标签操作', 'Tab actions')
              }
              title={t('标签操作', 'Tab actions')}
            />
          }
        >
          {isMobile && activeItem && (
            <span className="truncate font-semibold">{activeItem.label}</span>
          )}
          <ChevronDown />
        </DropdownMenuTrigger>
        <DropdownMenuContent align={isMobile ? 'start' : 'end'} className="min-w-48 max-w-72">
          {openItems.map((item) => {
            const Icon = item.icon
            return (
              <DropdownMenuItem
                key={item.id}
                onClick={() => selectTab(item.id)}
                aria-current={item.id === activeId ? 'page' : undefined}
              >
                <Icon aria-hidden="true" />
                <span className="min-w-0 flex-1 truncate">{item.label}</span>
                {item.id === activeId && <Check className="text-primary" />}
              </DropdownMenuItem>
            )
          })}
          <DropdownMenuSeparator />
          {isMobile && activeId && activeId !== homeId && (
            <DropdownMenuItem onClick={() => closeTab(activeId)}>
              <X />
              {t('关闭当前标签', 'Close tab')}
            </DropdownMenuItem>
          )}
          <DropdownMenuItem onClick={() => keepOnly(activeId)}>
            {t('关闭其他标签', 'Close others')}
          </DropdownMenuItem>
          <DropdownMenuItem onClick={closeAll}>{t('关闭全部标签', 'Close all')}</DropdownMenuItem>
        </DropdownMenuContent>
      </DropdownMenu>
    </nav>
  )
}
