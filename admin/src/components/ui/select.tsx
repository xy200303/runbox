import type { ReactNode } from 'react'
import { Select as Primitive } from '@base-ui/react/select'
import { Check, ChevronDown, Search } from 'lucide-react'
import { cn } from '@/lib/utils'

export interface SelectOption<V extends string = string> {
  value: V
  label: string
  icon?: ReactNode
  meta?: string
  triggerMeta?: string
  disabled?: boolean
}

export interface SelectProps<V extends string = string> {
  id?: string
  value: V
  onValueChange: (value: V) => void
  options: ReadonlyArray<SelectOption<V>>
  placeholder?: string
  disabled?: boolean
  searchable?: boolean
  searchPlaceholder?: string
  emptyText?: string
  align?: 'start' | 'center' | 'end'
  'aria-label'?: string
  'aria-invalid'?: boolean
  className?: string
  contentClassName?: string
}

export function Select<V extends string = string>({
  id,
  value,
  onValueChange,
  options,
  placeholder,
  disabled,
  searchable = false,
  searchPlaceholder = '搜索',
  emptyText = '无匹配项',
  align = 'start',
  'aria-label': ariaLabel,
  'aria-invalid': ariaInvalid,
  className,
  contentClassName,
}: SelectProps<V>) {
  const selected = options.find((item) => item.value === value)
  const control = (
    <Primitive.Root<V>
      items={options}
      value={value}
      disabled={disabled}
      onValueChange={(next) => {
        if (next !== null) onValueChange(next)
      }}
    >
      <Primitive.Trigger
        id={id}
        data-slot="select-trigger"
        aria-label={ariaLabel}
        aria-invalid={ariaInvalid}
        className={cn(
          'group/select inline-flex h-11 w-full min-w-0 cursor-pointer touch-manipulation items-center justify-between gap-2 ui-field px-3 py-1 font-sans text-sm font-normal text-foreground pointer-fine:h-9',
          className
        )}
      >
        {selected?.icon}
        <span
          className={cn('min-w-0 flex-1 truncate text-start', !selected && 'text-muted-foreground')}
        >
          {selected?.label ?? placeholder ?? ariaLabel}
        </span>
        {(selected?.triggerMeta ?? selected?.meta) && (
          <span className="shrink-0 text-xs text-muted-foreground tabular-nums">
            {selected?.triggerMeta ?? selected?.meta}
          </span>
        )}
        <ChevronDown className="size-4 shrink-0 text-muted-foreground transition-transform duration-150 motion-reduce:transition-none group-data-[popup-open]/select:rotate-180" />
      </Primitive.Trigger>
      <Primitive.Portal>
        <Primitive.Positioner
          align={align}
          alignItemWithTrigger={false}
          sideOffset={6}
          collisionPadding={12}
          className="outline-none"
        >
          <Primitive.Popup
            data-slot="floating-content"
            aria-label={ariaLabel}
            className={cn(
              'flex max-h-[var(--available-height)] w-auto min-w-[min(var(--anchor-width),92vw)] max-w-[min(24rem,92vw)] flex-col overflow-hidden rounded-xl border border-solid border-border bg-popover p-1 font-sans text-sm text-popover-foreground shadow-floating outline-none',
              searchable && 'w-[max(16rem,var(--anchor-width))]',
              contentClassName
            )}
          >
            {searchable && (
              <>
                <div className="mx-2 mb-1 flex shrink-0 items-center gap-2 border-0 border-b border-solid border-border px-1 text-muted-foreground">
                  <Search className="size-4" aria-hidden="true" />
                  <Primitive.Input
                    aria-label={searchPlaceholder}
                    placeholder={searchPlaceholder}
                    className="h-11 min-w-0 flex-1 border-0 bg-transparent font-sans text-base text-foreground outline-none placeholder:text-muted-foreground md:text-sm pointer-fine:h-9"
                  />
                </div>
                <Primitive.Empty className="px-3 py-4 text-center text-xs text-muted-foreground empty:hidden">
                  {emptyText}
                </Primitive.Empty>
              </>
            )}
            <Primitive.List className="max-h-64 overflow-y-auto overscroll-contain outline-none [scrollbar-width:thin]">
              {options.map((option) => (
                <Primitive.Item
                  key={option.value}
                  value={option.value}
                  disabled={option.disabled}
                  label={
                    searchable
                      ? option.label + ' ' + (option.meta ?? '') + ' ' + option.value
                      : option.label
                  }
                  className="flex min-h-11 cursor-pointer touch-manipulation items-center gap-2.5 rounded-lg px-2.5 py-1.5 outline-none select-none data-disabled:pointer-events-none data-disabled:opacity-45 data-highlighted:bg-muted data-selected:bg-selection data-selected:font-medium data-selected:text-accent-foreground pointer-fine:min-h-9"
                >
                  {option.icon}
                  <Primitive.ItemText className="min-w-0 flex-1 [overflow-wrap:anywhere]">
                    {option.label}
                  </Primitive.ItemText>
                  {option.meta && (
                    <span className="shrink-0 text-xs font-normal text-muted-foreground tabular-nums">
                      {option.meta}
                    </span>
                  )}
                  <Primitive.ItemIndicator>
                    <Check className="size-4 shrink-0 text-primary" />
                  </Primitive.ItemIndicator>
                </Primitive.Item>
              ))}
            </Primitive.List>
          </Primitive.Popup>
        </Primitive.Positioner>
      </Primitive.Portal>
    </Primitive.Root>
  )
  return searchable ? (
    <Primitive.FilterProvider autoHighlight="always">{control}</Primitive.FilterProvider>
  ) : (
    control
  )
}
