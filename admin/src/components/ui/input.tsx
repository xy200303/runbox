import type { ComponentProps } from 'react'
import { cn } from '@/lib/utils'

export function Input({ className, type, ...props }: ComponentProps<'input'>) {
  return (
    <input
      type={type}
      data-slot="input"
      className={cn(
        'h-11 w-full min-w-0 rounded-lg border border-solid border-[color-mix(in_srgb,var(--input)_48%,var(--border))] bg-background px-3 py-1 font-sans text-base text-foreground shadow-[0_1px_2px_rgb(15_23_42/0.03)] outline-none transition-[border-color,box-shadow,background-color] duration-150 motion-reduce:transition-none placeholder:text-muted-foreground/80 hover:border-input disabled:pointer-events-none disabled:cursor-not-allowed disabled:opacity-50 read-only:bg-muted/60 read-only:text-muted-foreground md:text-sm pointer-fine:h-9',
        'focus-visible:border-ring aria-invalid:border-destructive',
        '[&::-webkit-inner-spin-button]:appearance-none [&::-webkit-outer-spin-button]:appearance-none',
        className
      )}
      {...props}
    />
  )
}
