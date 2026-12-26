import { useEffect, useId, useMemo, useRef, useState, type KeyboardEvent } from 'react'
import { Check, ChevronDown, Search } from 'lucide-react'
import { Popover, PopoverContent, PopoverTrigger } from './popover'
import { cn } from '@/lib/utils'

export interface SelectOption<V extends string = string> {
  value: V
  label: string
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
  const listboxId = useId()
  const [open, setOpen] = useState(false)
  const [query, setQuery] = useState('')
  const [activeIndex, setActiveIndex] = useState(-1)
  const listRef = useRef<HTMLDivElement | null>(null)
  const searchRef = useRef<HTMLInputElement | null>(null)

  const selected = useMemo(() => options.find((item) => item.value === value), [options, value])

  const filtered = useMemo(() => {
    const keyword = query.trim().toLowerCase()
    if (!searchable || !keyword) return options
    return options.filter(
      (item) =>
        item.label.toLowerCase().includes(keyword) || item.value.toLowerCase().includes(keyword)
    )
  }, [options, query, searchable])

  function handleOpenChange(next: boolean) {
    if (disabled && next) return
    setOpen(next)
    if (!next) {
      setQuery('')
      return
    }
    const idx = options.findIndex((item) => item.value === value && !item.disabled)
    const fallback = options.findIndex((item) => !item.disabled)
    setActiveIndex(idx >= 0 ? idx : fallback)
  }

  useEffect(() => {
    if (!open || activeIndex < 0) return
    const node = listRef.current?.querySelector<HTMLElement>(`[data-option-index="${activeIndex}"]`)
    node?.scrollIntoView({ block: 'nearest' })
  }, [open, activeIndex])

  function moveFocus(step: 1 | -1 | 'first' | 'last') {
    if (!filtered.length) return
    if (step === 'first') {
      const idx = filtered.findIndex((item) => !item.disabled)
      if (idx >= 0) setActiveIndex(idx)
      return
    }
    if (step === 'last') {
      for (let i = filtered.length - 1; i >= 0; i -= 1) {
        if (!filtered[i].disabled) {
          setActiveIndex(i)
          return
        }
      }
      return
    }
    const total = filtered.length
    let cursor = activeIndex < 0 ? (step === 1 ? -1 : total) : activeIndex
    for (let count = 0; count < total; count += 1) {
      cursor = (cursor + step + total) % total
      if (!filtered[cursor]?.disabled) {
        setActiveIndex(cursor)
        return
      }
    }
  }

  function commitIndex(index: number) {
    const target = filtered[index]
    if (!target || target.disabled) return
    onValueChange(target.value)
    setOpen(false)
    setQuery('')
  }

  function handleListKeyDown(event: KeyboardEvent<HTMLElement>) {
    if (event.key === 'ArrowDown') {
      event.preventDefault()
      moveFocus(1)
    } else if (event.key === 'ArrowUp') {
      event.preventDefault()
      moveFocus(-1)
    } else if (event.key === 'Home') {
      event.preventDefault()
      moveFocus('first')
    } else if (event.key === 'End') {
      event.preventDefault()
      moveFocus('last')
    } else if (event.key === 'Enter' || (!searchable && event.key === ' ')) {
      event.preventDefault()
      if (activeIndex >= 0) commitIndex(activeIndex)
    }
  }

  return (
    <Popover open={open} onOpenChange={handleOpenChange}>
      <PopoverTrigger
        id={id}
        data-slot="select-trigger"
        data-state={open ? 'open' : 'closed'}
        role="combobox"
        aria-expanded={open}
        aria-haspopup="listbox"
        aria-controls={open ? listboxId : undefined}
        aria-label={ariaLabel}
        aria-invalid={ariaInvalid}
        disabled={disabled}
        onKeyDown={(event) => {
          if (!open && (event.key === 'ArrowDown' || event.key === 'ArrowUp')) {
            event.preventDefault()
            handleOpenChange(true)
          }
        }}
        className={cn(
          'group/select inline-flex h-11 w-full min-w-0 cursor-pointer touch-manipulation items-center justify-between gap-2 rounded-lg border border-solid border-[color-mix(in_srgb,var(--input)_48%,var(--border))] bg-background px-3 py-1 font-sans text-sm font-normal text-foreground shadow-[0_1px_2px_rgb(15_23_42/0.03)] outline-none transition-[border-color,box-shadow,background-color] duration-150 motion-reduce:transition-none pointer-fine:h-9',
          'hover:border-input hover:bg-muted/25',
          'focus-visible:border-ring',
          'data-[popup-open]:border-ring',
          'aria-invalid:border-destructive',
          'disabled:pointer-events-none disabled:cursor-not-allowed disabled:opacity-50',
          className
        )}
      >
        <span
          className={cn('min-w-0 flex-1 truncate text-start', !selected && 'text-muted-foreground')}
        >
          {selected?.label ?? placeholder ?? ''}
        </span>
        <ChevronDown className="size-4 shrink-0 text-muted-foreground transition-transform duration-150 motion-reduce:transition-none group-data-[popup-open]/select:rotate-180" />
      </PopoverTrigger>
      <PopoverContent
        align={align}
        initialFocus={searchable ? searchRef : listRef}
        className={cn(
          'w-auto min-w-[max(7.5rem,var(--anchor-width))] max-w-[min(24rem,92vw)] p-1',
          contentClassName
        )}
      >
        {searchable && (
          <div className="mb-1 flex items-center gap-2 border-0 border-b border-solid border-border px-2.5 pb-1">
            <Search className="size-3.5 shrink-0 text-muted-foreground" aria-hidden="true" />
            <input
              ref={searchRef}
              type="text"
              value={query}
              placeholder={searchPlaceholder}
              onChange={(event) => {
                setQuery(event.target.value)
                setActiveIndex(0)
              }}
              onKeyDown={handleListKeyDown}
              className="h-9 min-w-0 flex-1 border-0 bg-transparent font-sans text-base text-foreground outline-none placeholder:text-muted-foreground md:text-sm pointer-fine:h-8"
            />
          </div>
        )}
        <div
          ref={listRef}
          id={listboxId}
          role="listbox"
          aria-label={ariaLabel}
          tabIndex={-1}
          onKeyDown={searchable ? undefined : handleListKeyDown}
          className="max-h-64 overflow-y-auto outline-none [scrollbar-width:thin]"
        >
          {filtered.length === 0 ? (
            <div className="px-3 py-4 text-center text-xs text-muted-foreground">{emptyText}</div>
          ) : (
            filtered.map((option, index) => {
              const isSelected = option.value === value
              const isHighlighted = index === activeIndex
              return (
                <button
                  key={option.value}
                  type="button"
                  role="option"
                  tabIndex={-1}
                  data-option-index={index}
                  aria-selected={isSelected}
                  aria-disabled={option.disabled || undefined}
                  disabled={option.disabled}
                  onMouseEnter={() => {
                    if (!option.disabled) setActiveIndex(index)
                  }}
                  onClick={() => commitIndex(index)}
                  className={cn(
                    'flex min-h-10 w-full cursor-pointer touch-manipulation items-center justify-between gap-2.5 rounded-lg border-0 bg-transparent px-2.5 py-1.5 text-start font-sans text-sm text-popover-foreground outline-none transition-colors select-none pointer-fine:min-h-8',
                    isHighlighted && !isSelected && 'bg-muted text-foreground',
                    isSelected && 'bg-accent font-medium text-accent-foreground',
                    option.disabled && 'pointer-events-none cursor-not-allowed opacity-45'
                  )}
                >
                  <span className="min-w-0 flex-1 truncate">{option.label}</span>
                  {isSelected && <Check className="size-4 shrink-0 text-primary" />}
                </button>
              )
            })
          )}
        </div>
      </PopoverContent>
    </Popover>
  )
}
