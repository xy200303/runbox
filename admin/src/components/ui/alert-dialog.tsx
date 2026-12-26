import { AlertDialog as AlertDialogPrimitive } from '@base-ui/react/alert-dialog'
import { cn } from '@/lib/utils'

export const AlertDialog = AlertDialogPrimitive.Root
export const AlertDialogTrigger = AlertDialogPrimitive.Trigger
export const AlertDialogTitle = AlertDialogPrimitive.Title
export const AlertDialogDescription = AlertDialogPrimitive.Description
export const AlertDialogCancel = AlertDialogPrimitive.Close

export function AlertDialogContent({ className, ...props }: AlertDialogPrimitive.Popup.Props) {
  return (
    <AlertDialogPrimitive.Portal>
      <AlertDialogPrimitive.Backdrop
        forceRender
        data-slot="dialog-overlay"
        className="fixed inset-0 z-[1110] bg-black/45 backdrop-blur-[2px] transition-opacity duration-150 data-[ending-style]:opacity-0 data-[starting-style]:opacity-0 motion-reduce:transition-none dark:bg-black/65"
      />
      <AlertDialogPrimitive.Popup
        data-slot="dialog-content"
        className={cn(
          'fixed top-1/2 left-1/2 z-[1110] grid max-h-[90dvh] w-[min(26rem,92vw)] -translate-x-1/2 -translate-y-1/2 gap-4 overflow-auto overscroll-contain rounded-2xl border border-solid border-border/90 bg-popover p-6 font-sans text-sm leading-5 text-popover-foreground shadow-[0_28px_64px_-12px_rgb(15_23_42/0.34),0_10px_24px_-6px_rgb(15_23_42/0.16),0_0_0_1px_rgb(15_23_42/0.04)] outline-none dark:shadow-[0_32px_72px_-12px_rgb(0_0_0/0.72),0_12px_28px_-6px_rgb(0_0_0/0.45)]',
          '[&_h2]:m-0 [&_h2]:text-[1.0625rem] [&_h2]:font-semibold [&_h2]:tracking-tight [&_p]:m-0 [&_p]:text-muted-foreground',
          className
        )}
        {...props}
      />
    </AlertDialogPrimitive.Portal>
  )
}
