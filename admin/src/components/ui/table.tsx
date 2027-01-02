import * as React from 'react'
import { cn } from '@/lib/utils'

export function Table({ className, ...props }: React.ComponentProps<'table'>) {
  return (
    <div
      data-slot="table-container"
      tabIndex={props['aria-label'] ? 0 : undefined}
      role={props['aria-label'] ? 'region' : undefined}
      aria-label={props['aria-label']}
      className="relative w-full overflow-x-auto overscroll-x-contain outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-inset"
    >
      <table
        data-slot="table"
        className={cn('w-full border-collapse caption-bottom text-sm', className)}
        {...props}
      />
    </div>
  )
}

export function TableHeader({ className, ...props }: React.ComponentProps<'thead'>) {
  return <thead data-slot="table-header" className={cn('[&_tr]:border-b', className)} {...props} />
}

export function TableBody({ className, ...props }: React.ComponentProps<'tbody'>) {
  return (
    <tbody
      data-slot="table-body"
      className={cn('[&_tr:last-child]:border-0', className)}
      {...props}
    />
  )
}

export function TableRow({ className, ...props }: React.ComponentProps<'tr'>) {
  return (
    <tr
      data-slot="table-row"
      className={cn(
        'border-0 border-b border-solid border-border/80 transition-colors duration-100 hover:bg-(--row-hover) data-[state=selected]:bg-selection motion-reduce:transition-none',
        className
      )}
      {...props}
    />
  )
}

export function TableHead({ className, ...props }: React.ComponentProps<'th'>) {
  return (
    <th
      data-slot="table-head"
      className={cn(
        'h-10 bg-(--table-heading) px-3 text-start align-middle text-[0.8125rem] font-medium text-muted-foreground *:[[role=checkbox]]:translate-y-0.5',
        className
      )}
      {...props}
    />
  )
}

export function TableCell({ className, ...props }: React.ComponentProps<'td'>) {
  return (
    <td
      data-slot="table-cell"
      className={cn(
        'px-3 py-2 align-middle [overflow-wrap:anywhere] *:[[role=checkbox]]:translate-y-0.5 [&_code:not([class])]:rounded-md [&_code:not([class])]:bg-muted/80 [&_code:not([class])]:px-1.5 [&_code:not([class])]:py-0.5 [&_code:not([class])]:text-xs [&_code:not([class])]:text-foreground/90',
        className
      )}
      {...props}
    />
  )
}
