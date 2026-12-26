import { Popover as PopoverPrimitive } from '@base-ui/react/popover'
import { cn } from '@/lib/utils'

export const Popover = PopoverPrimitive.Root
export const PopoverTrigger = PopoverPrimitive.Trigger

export type PopoverContentProps = PopoverPrimitive.Popup.Props &
  Pick<
    PopoverPrimitive.Positioner.Props,
    'align' | 'alignOffset' | 'side' | 'sideOffset' | 'collisionPadding'
  >

export function PopoverContent({
  className,
  align = 'center',
  alignOffset = 0,
  side = 'bottom',
  sideOffset = 6,
  collisionPadding = 12,
  onWheel,
  onTouchMove,
  onClick,
  ...props
}: PopoverContentProps) {
  return (
    <PopoverPrimitive.Portal>
      <PopoverPrimitive.Positioner
        align={align}
        alignOffset={alignOffset}
        side={side}
        sideOffset={sideOffset}
        collisionPadding={collisionPadding}
        className="z-[1150] outline-none"
      >
        <PopoverPrimitive.Popup
          data-slot="floating-content"
          onWheel={(event) => {
            event.stopPropagation()
            onWheel?.(event)
          }}
          onTouchMove={(event) => {
            event.stopPropagation()
            onTouchMove?.(event)
          }}
          onClick={(event) => {
            event.stopPropagation()
            onClick?.(event)
          }}
          className={cn(
            'max-h-[var(--available-height)] w-72 max-w-[92vw] overflow-auto overscroll-contain rounded-xl border border-solid border-border bg-popover p-1 font-sans text-sm text-popover-foreground shadow-[0_12px_32px_-8px_rgb(15_23_42/0.18),0_4px_12px_-4px_rgb(15_23_42/0.08)] outline-none dark:shadow-[0_16px_36px_-8px_rgb(0_0_0/0.62),0_4px_12px_-4px_rgb(0_0_0/0.4)]',
            className
          )}
          {...props}
        />
      </PopoverPrimitive.Positioner>
    </PopoverPrimitive.Portal>
  )
}
