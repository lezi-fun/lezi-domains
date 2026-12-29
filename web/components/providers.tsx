'use client'

import { createContext, useCallback, useContext, useEffect, useState, useSyncExternalStore, type ReactNode } from 'react'
import { api, ApiError, sessionExpired, type Locale, type User } from '@/lib/api'
import { useJson } from '@/lib/client'

interface SiteConfig {
  allow_external_domains?: boolean
  site_name?: string
  currency_symbol?: string
  payment_configured?: boolean
  oauth?: { github?: boolean; google?: boolean; nodeloc?: boolean }
  login_plugins?: { id: string; name: string; icon?: string }[]
  nameserver_plugins?: { id: string; name: string; icon?: string; nameservers: string[] }[]
  default_nameservers?: string[]
  fossbilling?: { enabled: boolean; url: string }
}

interface Session {
  signedIn: boolean
  user?: User
}

interface Ui {
  language: Locale
  t: (zh: string, en: string) => string
  setLanguage: (locale: Locale) => void
  theme: 'dark' | 'light'
  toggleTheme: () => void
  siteName: string
  currency: string
  config?: SiteConfig
  session?: Session
  signIn: (token: string) => Promise<void>
  signOut: () => void
}

const UiContext = createContext<Ui | null>(null)

export function Providers({ children }: { children: ReactNode }) {
  const [language, setLocale] = useState<Locale>('zh-CN')
  const [theme, setTheme] = useState<'dark' | 'light'>('dark')
  const [session, setSession] = useState<Session>()
  const { data: config } = useJson<SiteConfig>('/public/site-config')

  useEffect(() => {
    const savedLocale = localStorage.getItem('locale') === 'en-US' ? 'en-US' : 'zh-CN'
    const savedTheme = localStorage.getItem('theme') === 'light' ? 'light' : 'dark'
    document.documentElement.lang = savedLocale
    document.documentElement.dataset.theme = savedTheme
    setLocale(savedLocale)
    setTheme(savedTheme)

    let controller: AbortController | undefined
    function refresh() {
      controller?.abort()
      const token = localStorage.getItem('token')
      if (!token) {
        setSession({ signedIn: false })
        return
      }
      controller = new AbortController()
      const { signal } = controller
      api<User>('/user/profile', { token, signal }).then(
        user => { if (!signal.aborted && localStorage.getItem('token') === token) setSession({ signedIn: true, user }) },
        error => {
          if (signal.aborted || localStorage.getItem('token') !== token) return
          if (error instanceof ApiError && error.status === 401) {
            localStorage.removeItem('token')
            setSession({ signedIn: false })
          } else {
            setSession({ signedIn: true })
          }
        },
      )
    }

    refresh()
    window.dispatchEvent(new Event('feok:hydrated'))
    const onStorage = (event: StorageEvent) => { if (event.key === 'token') refresh() }
    window.addEventListener(sessionExpired, refresh)
    window.addEventListener('storage', onStorage)

    return () => {
      controller?.abort()
      window.removeEventListener(sessionExpired, refresh)
      window.removeEventListener('storage', onStorage)
    }
  }, [])

  // Resource reads keyed on locale must not restart on a theme/config change.
  const t = useCallback((zh: string,en: string) => language === 'zh-CN' ? zh : en,[language])
  const value: Ui = {
    language,
    t,
    setLanguage(locale) {
      localStorage.setItem('locale', locale)
      document.documentElement.lang = locale
      setLocale(locale)
    },
    theme,
    toggleTheme() {
      const next = theme === 'dark' ? 'light' : 'dark'
      localStorage.setItem('theme', next)
      document.documentElement.dataset.theme = next
      setTheme(next)
    },
    siteName: config?.site_name || '乐子Domain',
    config,
    currency: config?.currency_symbol || 'NL',
    session,
    async signIn(token) {
      const user = await api<User>('/user/profile', { token, signal: AbortSignal.timeout(15000) })
      if (!user?.id) throw new Error('Invalid profile')
      localStorage.setItem('token', token)
      setSession({ signedIn: true, user })
    },
    signOut() {
      localStorage.removeItem('token')
      setSession({ signedIn: false })
    },
  }

  return <UiContext.Provider value={value}>{children}</UiContext.Provider>
}

// A streamed Suspense boundary can hydrate *after* the parent has restored
// the browser's locale/session. Its first client render must nevertheless
// match the original server markup (anonymous, Chinese, dark). The individual
// boundary switches to the latest context immediately after its hydration;
// ordinary client navigations do not wait for another effect.
const subscribeToHydration = () => () => {}
const clientSnapshot = () => true
const serverSnapshot = () => false
const serverPresentation = {
  language: 'zh-CN', theme: 'dark', t: (zh: string, _en: string) => zh,
  siteName: '乐子Domain', currency: 'NL', config: undefined, session: undefined,
} satisfies Pick<Ui, 'language' | 'theme' | 't' | 'siteName' | 'currency' | 'config' | 'session'>

export function useUi() {
  const context = useContext(UiContext)
  const hydrated = useSyncExternalStore(subscribeToHydration, clientSnapshot, serverSnapshot)
  if (!context) throw new Error('Providers is required.')
  return hydrated ? context : { ...context, ...serverPresentation }
}
