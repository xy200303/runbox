import { Dialog as SheetPrimitive } from '@base-ui/react/dialog'
import { cn } from '@/lib/utils'

export const Sheet = SheetPrimitive.Root
export const SheetTrigger = SheetPrimitive.Trigger
export const SheetTitle = SheetPrimitive.Title
export const SheetDescription = SheetPrimitive.Description
export const SheetClose = SheetPrimitive.Close
export const createSheetHandle = SheetPrimitive.createHandle
export type SheetHandle = SheetPrimitive.Handle<unknown>

export function SheetContent({
  side = 'right',
  className,
  ...props
}: SheetPrimitive.Popup.Props & { side?: 'left' | 'right' }) {
  return (
    <SheetPrimitive.Portal>
      <SheetPrimitive.Backdrop
        forceRender
        data-slot="sheet-overlay"
        className="fixed inset-0 bg-scrim backdrop-blur-[2px] transition-opacity duration-150 data-[ending-style]:opacity-0 data-[starting-style]:opacity-0 motion-reduce:transition-none"
      />
      <SheetPrimitive.Popup
        data-slot="sheet-content"
        data-side={side}
        className={cn(
          'fixed inset-y-0 flex h-dvh w-[min(28rem,100vw)] flex-col gap-4 overflow-auto overscroll-contain bg-background font-sans text-sm text-foreground shadow-dialog outline-none data-[side=left]:left-0 data-[side=right]:right-0',
          className
        )}
        {...props}
      />
    </SheetPrimitive.Portal>
  )
}
