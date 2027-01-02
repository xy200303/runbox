import { useEffect } from 'react'
import { LoaderCircle } from 'lucide-react'
import { toast } from 'sonner'
import { PasswordInput } from '@/components/modals'
import { Button } from '@/components/ui/button'
import { request } from '@/api'
import { AuthControls, Brand, useUI, useAction } from '@/ui'
import type { Session } from '@/types'

function Horizon() {
  return (
    <svg
      className="auth-horizon"
      viewBox="0 0 640 470"
      preserveAspectRatio="none"
      fill="none"
      aria-hidden="true"
    >
      <defs>
        <linearGradient id="crest" x1="0" y1="0" x2="1" y2=".1">
          <stop stopColor="currentColor" stopOpacity=".28" />
          <stop offset=".56" stopColor="currentColor" />
          <stop offset="1" stopColor="currentColor" stopOpacity=".6" />
        </linearGradient>
        <path
          id="spark"
          d="M0 -30 C4 -8 7 -5 25 0 C7 5 4 8 0 30 C-4 8 -7 5 -25 0 C-7 -5 -4 -8 0 -30Z"
        />
      </defs>
      <g fill="currentColor">
        <use href="#spark" transform="translate(372 105)" />
        <use href="#spark" transform="translate(413 74) scale(.39)" opacity=".7" />
        <use href="#spark" transform="translate(338 142) scale(.29)" opacity=".8" />
      </g>
      <g stroke="url(#crest)" strokeWidth="1.1">
        {Array.from({ length: 52 }, (_, i) => (
          <path
            key={i}
            opacity={0.85 - i * 0.012}
            d={
              'M-10 ' +
              (155 + i * 6) +
              ' C180 ' +
              (115 + i * 4) +
              ' 230 ' +
              (430 - i * 2) +
              ' 430 ' +
              (215 + i * 4) +
              ' S680 ' +
              (110 + i * 8) +
              ' 730 ' +
              (135 + i * 6)
            }
          />
        ))}
      </g>
      <g stroke="currentColor" strokeWidth="1" opacity=".32">
        {Array.from({ length: 32 }, (_, i) => (
          <path
            key={i}
            d={
              'M-10 ' +
              (296 + i * 6) +
              ' Q170 ' +
              (44 + i * 11) +
              ' 356 ' +
              (227 + i * 6) +
              ' T680 ' +
              (175 + i * 8)
            }
          />
        ))}
      </g>
    </svg>
  )
}

export function Login({ login, expired }: { login: (s: Session) => void; expired: boolean }) {
  const { t } = useUI()
  const { pending, run } = useAction()
  useEffect(() => {
    if (expired) {
      toast.info(t('会话已过期，请重新登录。', 'Session expired. Please sign in again.'))
    }
  }, [expired, t])
  return (
    <div className="auth-shell">
      <header className="auth-header">
        <Brand />
        <AuthControls />
      </header>
      <aside className="auth-cover" aria-hidden="true">
        <div className="auth-intro">
          <p>{t('隔离执行，即时响应', 'Isolated execution')}</p>
          <span>
            {t(
              '统一管理工作区、容器池与执行节点。',
              'Manage workspaces, container pools, and worker nodes.'
            )}
          </span>
        </div>
        <Horizon />
      </aside>
      <main className="auth-main">
        <div className="w-full min-w-0 max-w-[376px]">
          <div className="mb-6">
            <h1 className="m-0 text-[1.625rem] leading-[1.24] font-semibold tracking-[-0.025em] sm:text-[1.75rem]">
              {t('登录 Runbox 管理台', 'Sign in to Runbox Admin')}
            </h1>
            <p className="mt-2 mb-0 text-sm leading-relaxed text-muted-foreground">
              {t('输入访问令牌继续。', 'Enter your access token to continue.')}
            </p>
          </div>
          <form
            autoComplete="off"
            className="grid w-full gap-4.5"
            onSubmit={(event) => {
              event.preventDefault()
              const field = event.currentTarget.elements.namedItem('credential') as HTMLInputElement
              const value = field.value.trim()
              field.value = ''
              if (value)
                void run(async () =>
                  login(await request<Session>('session', 'POST', undefined, value))
                )
            }}
          >
            <div className="grid w-full min-w-0 gap-1.5">
              <label
                htmlFor="credential"
                className="text-[0.84375rem] leading-5 font-medium text-foreground/92"
              >
                {t('访问令牌', 'Access token')}
              </label>
              <PasswordInput
                id="credential"
                name="credential"
                autoComplete="off"
                spellCheck={false}
                disabled={pending}
                required
                className="h-11 w-full rounded-xl px-3.5 pointer-fine:h-10.5"
                placeholder={t('请输入 RUNBOX_TOKEN', 'Enter RUNBOX_TOKEN')}
              />
            </div>
            <Button
              type="submit"
              className="mt-1.5 h-11 w-full rounded-xl text-[0.90625rem] font-medium pointer-fine:h-10.5 pointer-fine:min-h-10.5"
              disabled={pending}
              aria-busy={pending}
            >
              {pending && <LoaderCircle className="motion-safe:animate-spin" aria-hidden="true" />}
              {t('登录', 'Sign in')}
            </Button>
          </form>
        </div>
      </main>
    </div>
  )
}
