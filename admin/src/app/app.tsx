import { useEffect, useState, useRef } from 'react'
import { createPortal } from 'react-dom'
import { useQuery } from '@tanstack/react-query'
import { Toaster } from 'sonner'
import { Button } from '@/components/ui/button'
import { TooltipProvider } from '@/components/ui/tooltip'
import { ApiError, cache, request } from '@/api'
import { Preferences, Problem, User, Pending } from '@/ui'
import type { Session } from '@/types'
import { Shell } from './shell'
import { Login } from './login'

export function App() {
  const [expired, setExpired] = useState(false)
  const [zh, language] = useState(() => localStorage.getItem('runbox.lang') !== 'en')
  const [dark, theme] = useState(() => localStorage.getItem('runbox.theme') === 'dark')
  const activeGrant = useRef<string | undefined>(undefined)
  const {
    data: session,
    error,
    isPending,
  } = useQuery({
    queryKey: ['session'],
    retry: false,
    staleTime: 30000,
    queryFn: async ({ signal }) => {
      try {
        const current = await request<Session>('session', 'GET', undefined, undefined, signal)
        if (!signal.aborted && activeGrant.current && activeGrant.current !== current.token_id) {
          cache.removeQueries({ predicate: (q) => q.queryKey[0] !== 'session' })
        }
        return current
      } catch (err) {
        if (err instanceof ApiError && err.status === 401) return null
        throw err
      }
    },
    refetchInterval: (q) => (q.state.data ? 30000 : false),
  })
  function reset(expired = false) {
    activeGrant.current = undefined
    void cache.cancelQueries({ queryKey: ['session'] })
    cache.removeQueries({ predicate: (query) => query.queryKey[0] !== 'session' })
    cache.setQueryData(['session'], null)
    setExpired(expired)
  }
  useEffect(() => {
    if (!session) return
    activeGrant.current = session.token_id
    const logout = () => reset(true)
    const timer = setTimeout(logout, Math.max(0, Date.parse(session.expires_at) - Date.now()))
    window.addEventListener('runbox-expired', logout)
    window.addEventListener('pagehide', logout)
    return () => {
      clearTimeout(timer)
      window.removeEventListener('runbox-expired', logout)
      window.removeEventListener('pagehide', logout)
    }
  }, [session])
  useEffect(() => {
    const root = document.documentElement
    root.setAttribute('data-theme-switching', '')
    root.lang = zh ? 'zh-CN' : 'en'
    root.classList.toggle('dark', dark)
    root.dataset.theme = dark ? 'dark' : 'light'
    root.style.colorScheme = dark ? 'dark' : 'light'
    document.title = 'Runbox Admin'
    try {
      localStorage.setItem('runbox.lang', zh ? 'zh' : 'en')
      localStorage.setItem('runbox.theme', dark ? 'dark' : 'light')
    } catch {
      /* ignore */
    }
    const id = requestAnimationFrame(() => {
      root.removeAttribute('data-theme-switching')
    })
    return () => cancelAnimationFrame(id)
  }, [dark, zh])
  return (
    <Preferences.Provider
      value={{
        t: (z, e) => (zh ? z : e),
        zh,
        dark,
        toggleLang: () => language(!zh),
        setLang: (nextZh) => language(nextZh),
        toggleTheme: () => theme(!dark),
      }}
    >
      <TooltipProvider delay={320} closeDelay={140}>
        {createPortal(
          <Toaster
            position="top-center"
            visibleToasts={1}
            duration={2400}
            mobileOffset={{ top: 64 }}
            theme={dark ? 'dark' : 'light'}
          />,
          document.body
        )}
        {session ? (
          <User.Provider value={session}>
            <Shell key={session.token_id} signOut={() => reset()} />
          </User.Provider>
        ) : isPending ? (
          <div className="entry-state">
            <Pending loading error={null} />
          </div>
        ) : error ? (
          <div className="entry-state">
            <div className="grid max-w-md gap-4">
              <Problem error={error} />
              <Button onClick={() => location.reload()}>{zh ? '重新连接' : 'Reconnect'}</Button>
            </div>
          </div>
        ) : (
          <Login
            expired={expired}
            login={(data) => {
              cache.setQueryData(['session'], data)
              setExpired(false)
            }}
          />
        )}
      </TooltipProvider>
    </Preferences.Provider>
  )
}
