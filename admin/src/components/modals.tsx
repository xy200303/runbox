import { type ComponentProps, type ReactNode, useState } from 'react'
import { CircleAlert, Eye, EyeOff, X } from 'lucide-react'
import { cn } from '@/lib/utils'
import { Dialog, DialogContent, DialogDescription, DialogTitle } from '@/components/ui/dialog'
import {
  AlertDialog,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogTitle,
} from '@/components/ui/alert-dialog'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { useUI } from '@/ui'

interface FormDialogProps {
  title: string
  description?: ReactNode
  children: ReactNode
  onClose: () => void
  onSubmit?: ComponentProps<'form'>['onSubmit']
  busy?: boolean
  disabled?: boolean
  submitLabel?: string
  footer?: ReactNode
  wide?: boolean
}

export function FormDialog({
  title,
  description,
  children,
  onClose,
  onSubmit,
  busy,
  disabled,
  submitLabel,
  footer,
  wide,
}: FormDialogProps) {
  const { t } = useUI()
  const body = (
    <>
      <div
        data-slot="form-dialog-body"
        className="relative grid min-h-0 min-w-0 flex-1 grid-cols-1 content-start gap-4 overflow-y-auto overscroll-contain px-5 py-4"
      >
        {children}
      </div>
      {footer !== undefined ? (
        footer
      ) : onSubmit ? (
        <div className="flex shrink-0 flex-wrap items-center justify-end gap-2 border-0 border-t border-solid border-border/70 bg-popover px-3 py-3 @md/form:px-5">
          <Button variant="ghost" className="min-w-20" disabled={busy} onClick={onClose}>
            {t('取消', 'Cancel')}
          </Button>
          <Button type="submit" className="min-w-20" disabled={busy || disabled}>
            {busy ? t('处理中…', 'Saving…') : (submitLabel ?? t('保存', 'Save'))}
          </Button>
        </div>
      ) : null}
    </>
  )

  return (
    <Dialog
      open
      disablePointerDismissal={Boolean(onSubmit)}
      onOpenChange={(open) => {
        if (!open && !busy) onClose()
      }}
    >
      <DialogContent
        className={cn(
          'flex max-h-[88dvh] flex-col gap-0 overflow-clip p-0',
          wide ? 'w-[min(48rem,94vw)]' : 'w-[min(34rem,94vw)]'
        )}
      >
        <div className="flex shrink-0 items-start justify-between gap-3 border-0 border-b border-solid border-border/70 px-5 py-3.5">
          <div className="min-w-0 flex-1">
            <DialogTitle className="[overflow-wrap:anywhere]">{title}</DialogTitle>
            {description && (
              <DialogDescription className="mt-1 text-[0.8125rem] leading-relaxed">
                {description}
              </DialogDescription>
            )}
          </div>
          <Button
            variant="ghost"
            size="icon"
            className="pointer-fine:size-8"
            disabled={busy}
            onClick={onClose}
            aria-label={t('关闭', 'Close')}
          >
            <X />
          </Button>
        </div>
        {onSubmit ? (
          <form
            className="@container/form flex min-h-0 flex-1 flex-col"
            autoComplete="off"
            onSubmit={(event) => {
              if (busy || disabled) event.preventDefault()
              else onSubmit(event)
            }}
          >
            {body}
          </form>
        ) : (
          <div className="@container/form flex min-h-0 flex-1 flex-col">{body}</div>
        )}
      </DialogContent>
    </Dialog>
  )
}

export function Field({
  id,
  label,
  hint,
  invalid,
  children,
}: {
  id?: string
  label: string
  hint?: ReactNode
  invalid?: boolean | string
  children: ReactNode
}) {
  return (
    <div
      data-field-invalid={invalid ? true : undefined}
      className="relative grid min-w-0 grid-cols-1 content-start gap-1.5 [overflow-wrap:anywhere]"
    >
      <label htmlFor={id} className="font-medium text-foreground">
        {label}
      </label>
      {children}
      {hint && <div className="text-[0.8125rem] leading-5 text-muted-foreground">{hint}</div>}
      {invalid && typeof invalid === 'string' && (
        <span role="alert" className="text-[0.8125rem] text-destructive">
          {invalid}
        </span>
      )}
    </div>
  )
}

export function PasswordInput({ className, ...props }: ComponentProps<'input'>) {
  const [shown, setShown] = useState(false)
  const { t } = useUI()
  return (
    <div className="relative flex w-full items-center">
      <Input
        autoComplete="new-password"
        {...props}
        className={cn('ui-password pr-11', className)}
        type={shown ? 'text' : 'password'}
      />
      <Button
        size="icon"
        variant="ghost"
        className="absolute inset-y-0 right-1 my-auto focus-visible:ring-offset-0 pointer-fine:size-8"
        disabled={props.disabled}
        onMouseDown={(event) => event.preventDefault()}
        aria-label={shown ? t('隐藏', 'Hide') : t('显示', 'Show')}
        onClick={() => setShown(!shown)}
      >
        {shown ? <EyeOff aria-hidden="true" /> : <Eye aria-hidden="true" />}
      </Button>
    </div>
  )
}

export function ConfirmModal({
  open = true,
  title,
  description,
  confirmText,
  danger = true,
  loading = false,
  error,
  onCancel,
  onConfirm,
}: {
  open?: boolean
  title: string
  description: ReactNode
  confirmText?: string
  danger?: boolean
  loading?: boolean
  error?: ReactNode
  onCancel: () => void
  onConfirm: () => void
}) {
  const { t } = useUI()
  return (
    <AlertDialog
      open={open}
      onOpenChange={(next) => {
        if (!next && !loading) onCancel()
      }}
    >
      <AlertDialogContent>
        <AlertDialogTitle className="flex items-center gap-2">
          <CircleAlert className="size-5 shrink-0 text-warning" />
          <span>{title}</span>
        </AlertDialogTitle>
        <AlertDialogDescription
          render={<div className="text-muted-foreground [overflow-wrap:anywhere]" />}
        >
          {description}
        </AlertDialogDescription>
        {error}
        <div className="flex flex-wrap justify-end gap-2 pt-2">
          <AlertDialogCancel
            render={<Button variant="ghost" className="min-w-20" disabled={loading} />}
          >
            {t('取消', 'Cancel')}
          </AlertDialogCancel>
          <Button
            variant={danger ? 'destructive' : 'default'}
            className="min-w-20"
            disabled={loading}
            onClick={onConfirm}
          >
            {loading ? t('处理中…', 'Working…') : (confirmText ?? title)}
          </Button>
        </div>
      </AlertDialogContent>
    </AlertDialog>
  )
}
