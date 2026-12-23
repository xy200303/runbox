// Adapted from shadcn/ui's Radix dialog composition (MIT).
import * as DialogPrimitive from '@radix-ui/react-dialog'
import { X } from 'lucide-react'
import type { ReactNode } from 'react'

export function Dialog({
  title,
  description,
  closeLabel,
  onClose,
  children,
  wide = false,
}: {
  title: string
  description?: string
  closeLabel: string
  onClose: () => void
  children: ReactNode
  wide?: boolean
}) {
  return (
    <DialogPrimitive.Root
      open
      onOpenChange={(open) => {
        if (!open) onClose()
      }}
    >
      <DialogPrimitive.Portal>
        <DialogPrimitive.Overlay className="overlay" />
        <DialogPrimitive.Content
          className={'dialog' + (wide ? ' wide' : '')}
          {...(!description ? { 'aria-describedby': undefined } : {})}
        >
          <div className="flex items-center justify-between gap-3">
            <DialogPrimitive.Title>{title}</DialogPrimitive.Title>
            <DialogPrimitive.Close className="icon" aria-label={closeLabel}>
              <X />
            </DialogPrimitive.Close>
          </div>
          {description && (
            <DialogPrimitive.Description className="muted">
              {description}
            </DialogPrimitive.Description>
          )}
          {children}
        </DialogPrimitive.Content>
      </DialogPrimitive.Portal>
    </DialogPrimitive.Root>
  )
}
