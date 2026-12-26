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
        className="fixed inset-0 z-[1050] bg-black/45 backdrop-blur-[2px] transition-opacity duration-150 data-[ending-style]:opacity-0 data-[starting-style]:opacity-0 motion-reduce:transition-none dark:bg-black/65"
      />
      <SheetPrimitive.Popup
        data-slot="sheet-content"
        data-side={side}
        className={cn(
          'fixed inset-y-0 z-[1050] flex h-dvh w-[min(28rem,100vw)] flex-col gap-4 overflow-auto overscroll-contain bg-background font-sans text-sm text-foreground shadow-[0_28px_64px_-12px_rgb(15_23_42/0.32),0_8px_24px_-6px_rgb(15_23_42/0.14)] outline-none data-[side=left]:left-0 data-[side=right]:right-0 dark:shadow-[0_32px_72px_-12px_rgb(0_0_0/0.72)]',
          className
        )}
        {...props}
      />
    </SheetPrimitive.Portal>
  )
}
