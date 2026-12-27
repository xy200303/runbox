import { useState } from 'react'
import { toast } from 'sonner'
import type { Token } from '../types'
import { request } from '../api'
import { Field, FormDialog } from '../components/modals'
import { Select } from '../components/ui/select'
import { useUI, useAction, short } from '../ui'
import type { Issued } from './forms'

export function RotateTokenDialog({
  token,
  onRotated,
  close,
}: {
  token: Token
  onRotated: (issued: Issued) => void
  close: () => void
}) {
  const { t } = useUI()
  const { pending, run } = useAction()
  const [grace, setGrace] = useState('3600')

  return (
    <FormDialog
      title={t('平滑轮换访问令牌', 'Rotate Access Token')}
      description={
        (token.label ? `${token.label} · ` : '') + (token.token_preview || short(token.id))
      }
      busy={pending}
      submitLabel={t('生成新令牌', 'Rotate token')}
      onClose={close}
      onSubmit={(e) => {
        e.preventDefault()
        void run(async () => {
          const graceSeconds = Number(grace) || 0
          const out = await request<Issued>(
            'tokens/' + encodeURIComponent(token.id) + '/rotate',
            'POST',
            graceSeconds > 0 ? { grace_seconds: graceSeconds } : undefined
          )
          toast.success(
            graceSeconds > 0
              ? t('新令牌已生成，旧令牌进入宽限期', 'Rotated with grace period')
              : t('令牌已轮换，旧令牌已作废', 'Token rotated')
          )
          onRotated(out)
        })
      }}
    >
      <Field id="rotate-grace" label={t('旧令牌宽限期', 'Old token grace period')}>
        <Select
          id="rotate-grace"
          aria-label={t('旧令牌宽限期', 'Old token grace period')}
          value={grace}
          onValueChange={setGrace}
          options={[
            { value: '3600', label: t('保留 1 小时（零停机推荐）', '1 hour grace (Recommended)') },
            { value: '21600', label: t('保留 6 小时', '6 hours grace') },
            { value: '86400', label: t('保留 24 小时', '24 hours grace') },
            { value: '0', label: t('立即作废旧令牌', 'Expire immediately (0s)') },
          ]}
        />
      </Field>
    </FormDialog>
  )
}
