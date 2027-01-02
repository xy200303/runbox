import type { ComponentProps } from 'react'
import { cn } from '@/lib/utils'

export function Input({ className, type, ...props }: ComponentProps<'input'>) {
  return (
    <input
      type={type}
      data-slot="input"
      className={cn(
        'h-11 w-full min-w-0 ui-field px-3 py-1 text-base text-foreground placeholder:text-muted-foreground/80 read-only:border-transparent read-only:bg-muted read-only:text-muted-foreground md:text-sm pointer-fine:h-9',
        '[&::-webkit-inner-spin-button]:appearance-none [&::-webkit-outer-spin-button]:appearance-none',
        className
      )}
      {...props}
    />
  )
}
