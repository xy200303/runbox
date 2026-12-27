import type { ComponentProps } from 'react'
import { mergeProps } from '@base-ui/react/merge-props'
import { useRender } from '@base-ui/react/use-render'
import { cva, type VariantProps } from 'class-variance-authority'
import { cn } from '@/lib/utils'

export const buttonVariants = cva(
  'inline-flex shrink-0 cursor-pointer touch-manipulation items-center justify-center gap-2 rounded-lg border-0 font-sans text-sm font-medium no-underline outline-none transition-[background-color,border-color,color,box-shadow,transform] duration-150 motion-reduce:transition-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-2 focus-visible:ring-offset-background disabled:pointer-events-none disabled:opacity-55 [&_svg]:pointer-events-none [&_svg]:shrink-0 [&_svg:not([class*="size-"])]:size-4',
  {
    variants: {
      variant: {
        default:
          'active:scale-[0.98] motion-reduce:active:scale-100 bg-primary text-primary-foreground shadow-[0_1px_2px_rgb(15_23_42/0.12),inset_0_1px_0_rgb(255_255_255/0.14)] hover:bg-primary/92',
        destructive:
          'active:scale-[0.98] motion-reduce:active:scale-100 bg-destructive text-background shadow-[0_1px_2px_rgb(15_23_42/0.12)] hover:bg-destructive/90',
        outline:
          'active:scale-[0.98] motion-reduce:active:scale-100 border border-solid border-[color-mix(in_srgb,var(--input)_42%,var(--border))] bg-background text-foreground shadow-[0_1px_2px_rgb(15_23_42/0.03)] hover:border-input/80 hover:bg-muted/65',
        secondary: 'bg-secondary text-secondary-foreground hover:bg-secondary/80',
        ghost:
          'active:scale-[0.98] motion-reduce:active:scale-100 bg-transparent text-muted-foreground hover:bg-muted/80 hover:text-foreground',
        link: 'bg-transparent text-primary underline-offset-4 hover:underline',
      },
      size: {
        default: 'min-h-11 px-3.5 py-1.5 pointer-fine:min-h-9',
        sm: 'min-h-9 px-2.5 py-1 text-xs pointer-fine:min-h-8',
        lg: 'min-h-11 px-5 py-2 pointer-fine:min-h-10',
        icon: 'size-11 p-0 pointer-fine:size-9',
        link: 'min-h-11 p-0 pointer-fine:min-h-7',
      },
    },
    defaultVariants: { variant: 'default', size: 'default' },
  }
)

export function Button({
  className,
  variant,
  size,
  type = 'button',
  render,
  ...props
}: ComponentProps<'button'> &
  VariantProps<typeof buttonVariants> & {
    render?: useRender.RenderProp
  }) {
  return useRender({
    defaultTagName: 'button',
    render,
    props: mergeProps<'button'>(
      {
        type: render ? undefined : type,
        className: cn(buttonVariants({ variant, size, className })),
        'data-slot': 'button',
      } as ComponentProps<'button'>,
      props
    ),
  })
}
