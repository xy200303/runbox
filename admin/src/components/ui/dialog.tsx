import { Dialog as DialogPrimitive } from '@base-ui/react/dialog'
import { cn } from '@/lib/utils'

export const Dialog = DialogPrimitive.Root
export const DialogTrigger = DialogPrimitive.Trigger
export const DialogTitle = DialogPrimitive.Title
export const DialogDescription = DialogPrimitive.Description
export const DialogClose = DialogPrimitive.Close

export function DialogContent({ className, ...props }: DialogPrimitive.Popup.Props) {
  return (
    <DialogPrimitive.Portal>
      <DialogPrimitive.Backdrop
        forceRender
        data-slot="dialog-overlay"
        className="fixed inset-0 bg-scrim backdrop-blur-[2px] transition-opacity duration-150 data-[ending-style]:opacity-0 data-[starting-style]:opacity-0 motion-reduce:transition-none"
      />
      <DialogPrimitive.Popup
        data-slot="dialog-content"
        className={cn(
          'fixed top-1/2 left-1/2 grid max-h-[90dvh] w-[min(28rem,92vw)] -translate-x-1/2 -translate-y-1/2 content-start gap-4 overflow-auto overscroll-contain rounded-2xl border border-solid border-border/90 bg-popover p-6 font-sans text-sm leading-5 text-popover-foreground shadow-dialog outline-none',
          '[&_h2]:m-0 [&_h2]:text-[1.0625rem] [&_h2]:font-semibold [&_h2]:tracking-tight [&_p]:m-0 [&_p]:text-muted-foreground',
          className
        )}
        {...props}
      />
    </DialogPrimitive.Portal>
  )
}
