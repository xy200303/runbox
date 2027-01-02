import { Tooltip as TooltipPrimitive } from '@base-ui/react/tooltip'
import { cn } from '@/lib/utils'

export const TooltipProvider = TooltipPrimitive.Provider
export const Tooltip = TooltipPrimitive.Root
export const TooltipTrigger = TooltipPrimitive.Trigger

export type TooltipContentProps = TooltipPrimitive.Popup.Props &
  Pick<
    TooltipPrimitive.Positioner.Props,
    'align' | 'alignOffset' | 'side' | 'sideOffset' | 'collisionPadding'
  >

export function TooltipContent({
  className,
  side = 'top',
  align = 'center',
  alignOffset = 0,
  sideOffset = 6,
  collisionPadding = 8,
  ...props
}: TooltipContentProps) {
  return (
    <TooltipPrimitive.Portal>
      <TooltipPrimitive.Positioner
        side={side}
        align={align}
        alignOffset={alignOffset}
        sideOffset={sideOffset}
        collisionPadding={collisionPadding}
        className="pointer-events-none data-[anchor-hidden]:invisible"
      >
        <TooltipPrimitive.Popup
          data-slot="floating-content"
          className={cn(
            'max-w-[min(20rem,var(--available-width))] rounded-lg bg-foreground px-2.5 py-1.5 font-sans text-xs leading-snug wrap-anywhere text-background shadow-floating',
            className
          )}
          {...props}
        />
      </TooltipPrimitive.Positioner>
    </TooltipPrimitive.Portal>
  )
}
