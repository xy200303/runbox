import { createContext, useContext } from 'react'
import { Tabs as TabsPrimitive } from '@base-ui/react/tabs'
import { cn } from '@/lib/utils'

type TabsVariant = 'line' | 'pill'

const TabsVariantContext = createContext<TabsVariant>('line')

export const Tabs = TabsPrimitive.Root
export const TabsContent = TabsPrimitive.Panel

export function TabsList({
  className,
  variant = 'line',
  ...props
}: TabsPrimitive.List.Props & { variant?: TabsVariant }) {
  return (
    <TabsVariantContext.Provider value={variant}>
      <TabsPrimitive.List
        data-slot="tabs-list"
        data-variant={variant}
        className={cn(
          variant === 'line'
            ? 'flex w-full max-w-full items-center gap-6 overflow-x-auto overflow-y-hidden border-0 border-b border-solid border-border bg-transparent p-0 text-muted-foreground [scrollbar-width:none]'
            : 'inline-flex max-w-full items-center gap-1 rounded-lg bg-muted p-1 text-muted-foreground',
          className
        )}
        {...props}
      />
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
          ? 'group/tab relative inline-flex min-h-11 shrink-0 cursor-pointer touch-manipulation items-center justify-center gap-1.5 border-0 bg-transparent px-1 py-2.5 font-sans text-sm font-normal text-muted-foreground outline-none transition-colors duration-150 after:pointer-events-none after:absolute after:inset-x-0 after:bottom-0 after:h-0.5 after:rounded-full after:bg-transparent after:transition-colors after:duration-150 hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-inset data-[active]:font-semibold data-[active]:text-primary data-[active]:after:bg-primary pointer-fine:min-h-10 motion-reduce:transition-none [&_svg]:size-4'
          : 'group/tab inline-flex min-h-11 cursor-pointer touch-manipulation items-center justify-center gap-1.5 rounded-md border-0 bg-transparent px-3 py-1 font-sans text-[0.8125rem] font-medium text-inherit outline-none transition-colors hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring data-[active]:bg-background data-[active]:text-foreground data-[active]:shadow-sm dark:data-[active]:bg-[color-mix(in_srgb,var(--foreground)_11%,var(--muted))] dark:data-[active]:ring-1 dark:data-[active]:ring-white/10 pointer-fine:min-h-8 motion-reduce:transition-none',
        className
      )}
      {...props}
    />
  )
}
