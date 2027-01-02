import type { ComponentProps } from 'react'
import { mergeProps } from '@base-ui/react/merge-props'
import { useRender } from '@base-ui/react/use-render'
import { cva, type VariantProps } from 'class-variance-authority'
import { cn } from '@/lib/utils'

export const buttonVariants = cva(
  'inline-flex shrink-0 cursor-pointer appearance-none touch-manipulation items-center justify-center gap-1.5 rounded-lg border-0 border-solid border-button-edge font-sans text-sm font-medium no-underline outline-none transition-[background-color,border-color,color,box-shadow,scale] duration-150 ease-out active:duration-75 motion-reduce:transition-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-2 focus-visible:ring-offset-background disabled:pointer-events-none disabled:opacity-55 [&_svg]:pointer-events-none [&_svg]:shrink-0 [&_svg:not([class*="size-"])]:size-4',
  {
    variants: {
      variant: {
        default:
          'bg-primary text-primary-foreground shadow-action hover:bg-[color-mix(in_srgb,var(--primary)_92%,var(--foreground))] active:bg-[color-mix(in_srgb,var(--primary)_84%,var(--foreground))] active:shadow-pressed active:scale-[0.99] motion-reduce:active:scale-100',
        destructive:
          'bg-destructive text-background shadow-control hover:bg-[color-mix(in_srgb,var(--destructive)_92%,var(--foreground))] active:shadow-pressed active:scale-[0.99] motion-reduce:active:scale-100',
        outline:
          'border bg-background text-foreground hover:border-button-edge-hover hover:bg-selection focus-visible:border-button-edge-hover data-[popup-open]:border-button-edge-hover data-[popup-open]:bg-selection active:border-primary active:bg-accent active:shadow-pressed active:scale-[0.99] motion-reduce:active:scale-100',
        ghost:
          'bg-transparent text-muted-foreground hover:bg-muted hover:text-foreground active:bg-selection data-[popup-open]:bg-selection data-[popup-open]:text-accent-foreground active:scale-[0.99] motion-reduce:active:scale-100',
        link: 'bg-transparent text-primary underline-offset-4 hover:underline',
      },
      size: {
        default: 'min-h-11 px-3 py-1.5 pointer-fine:min-h-9',
        sm: 'min-h-9 px-2.5 py-1 text-[0.8125rem] pointer-fine:min-h-8',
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
