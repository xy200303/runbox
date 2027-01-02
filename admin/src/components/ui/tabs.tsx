import { createContext, useContext } from 'react'
import { Tabs as TabsPrimitive } from '@base-ui/react/tabs'
import { cn } from '@/lib/utils'

type TabsVariant = 'line' | 'pill'

const TabsVariantContext = createContext<TabsVariant>('line')

export const Tabs = TabsPrimitive.Root

export function TabsContent({ className, ...props }: TabsPrimitive.Panel.Props) {
  return (
    <TabsPrimitive.Panel
      data-slot="tabs-content"
      className={cn('ui-tab-panel', className)}
      {...props}
    />
  )
}

export function TabsList({
  className,
  variant = 'line',
  children,
  ...props
}: TabsPrimitive.List.Props & { variant?: TabsVariant }) {
  return (
    <TabsVariantContext.Provider value={variant}>
      <TabsPrimitive.List
        data-slot="tabs-list"
        data-variant={variant}
        className={cn(
          'relative',
          variant === 'line'
            ? 'flex w-full max-w-full items-center gap-6 overflow-x-auto overflow-y-hidden border-0 border-b border-solid border-border bg-transparent p-0 text-muted-foreground [scrollbar-width:none]'
            : 'inline-flex max-w-full items-center gap-1 rounded-[calc(var(--radius)+2px)] bg-muted p-1 text-muted-foreground',
          className
        )}
        {...props}
      >
        {children}
        <TabsPrimitive.Indicator
          data-slot="tabs-indicator"
          className={cn(
            'pointer-events-none absolute z-0 transition-[left,top,width,height] duration-200 ease-[cubic-bezier(0.16,1,0.3,1)] motion-reduce:transition-none',
            variant === 'line'
              ? 'bottom-0 left-[var(--active-tab-left)] h-0.5 w-[var(--active-tab-width)] rounded-full bg-primary'
              : 'top-[var(--active-tab-top)] left-[var(--active-tab-left)] h-[var(--active-tab-height)] w-[var(--active-tab-width)] rounded-md bg-background shadow-control dark:bg-[color-mix(in_srgb,var(--foreground)_11%,var(--muted))] dark:ring-1 dark:ring-white/10'
          )}
        />
      </TabsPrimitive.List>
    </TabsVariantContext.Provider>
  )
}

export function TabsTrigger({ className, ...props }: TabsPrimitive.Tab.Props) {
  const variant = useContext(TabsVariantContext)
  return (
    <TabsPrimitive.Tab
      data-slot="tabs-trigger"
      className={cn(
        variant === 'line'
          ? 'group/tab relative z-1 inline-flex min-h-11 shrink-0 cursor-pointer touch-manipulation items-center justify-center gap-1.5 border-0 bg-transparent px-1 py-2.5 font-sans text-sm font-normal text-muted-foreground outline-none transition-colors duration-150 hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-inset data-[active]:font-semibold data-[active]:text-primary pointer-fine:min-h-10 motion-reduce:transition-none'
          : 'group/tab relative z-1 inline-flex min-h-11 cursor-pointer touch-manipulation items-center justify-center gap-1.5 rounded-md border-0 bg-transparent px-3 py-1 font-sans text-[0.8125rem] font-medium text-inherit outline-none transition-colors hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring data-[active]:text-foreground pointer-fine:min-h-8 motion-reduce:transition-none',
        className
      )}
      {...props}
    />
  )
}
