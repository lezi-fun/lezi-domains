'use client'

import { createContext, Fragment, useContext, useEffect, useLayoutEffect, useRef, useState } from 'react'
import { useParams, usePathname, useSearchParams } from 'next/navigation'
import { observable, configure } from 'mobx'
import { useUi } from '@/components/providers'
import { readMessage } from './locales'

configure({ enforceActions: 'never' })

// Each form owns its state. MobX tracks nested edits and only redraws observers
// that read the changed fields, including individual rows and modal forms.
export function useModel(initial) {
  return useState(() => observable(initial))[0]
}

export function useBox(value) {
  return useModel({ value })
}

export function derived(read) {
  return { get value() { return read() } }
}

// Kick off page requests during the commit. React can defer passive effects
// until the view transition has finished, leaving the loader up for its duration.
export function useMount(start) {
  useLayoutEffect(() => { void start() }, [])
}

export function useUnmount(cleanup) {
  useLayoutEffect(() => cleanup, [])
}

export function useWatch(source, callback, { immediate = false } = {}) {
  const value = typeof source === 'function' ? source() : 'value' in source ? source.value : JSON.stringify(source)
  const previous = useRef(value)
  const initial = useRef(true)
  useEffect(() => {
    if ((initial.current && immediate) || !Object.is(previous.current, value)) {
      callback(value, initial.current ? undefined : previous.current)
    }
    previous.current = value
    initial.current = false
  }, [value])
}

export function afterPaint() {
  return new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve)))
}

export function toNumber(input) {
  return input === '' || !Number.isFinite(Number(input)) ? input : Number(input)
}

export const ToastContext = createContext(null)
export const useToast = () => useContext(ToastContext)

export function useRoute() {
  const path = usePathname()
  const params = useParams()
  const query = Object.fromEntries(useSearchParams())
  return { path, params, query, hash: typeof window === 'undefined' ? '' : window.location.hash }
}

export { useRouter } from 'next/navigation'

function format(message, params) {
  const count = typeof params === 'number' ? params : params?.count ?? params?.n
  if (count != null && message.includes(' | ')) {
    const choices = message.split(' | ')
    message = choices.length === 3 && count === 0 ? choices[0] : choices.at(count === 1 ? -2 : -1)
  }
  return message.replace(/\{([\w]+)\}/g, (match, name) =>
    params?.[name] ?? (['n', 'count'].includes(name) ? count : undefined) ?? match)
}

export function useI18n() {
  const { language } = useUi()
  return {
    t: (key, params) => format(readMessage(language, key) ?? key, params),
    te: key => readMessage(language, key) != null,
    locale: { value: language },
  }
}

export function Message({ tag: Tag = 'span', keypath, className, id, tabIndex, ...slots }) {
  const { t } = useI18n()
  return <Tag className={className} id={id} tabIndex={tabIndex}>
    {t(keypath).split(/\{(\w+)\}/).map((text, i) => <Fragment key={i}>
      {i % 2 === 0 ? text : slots[text]}
    </Fragment>)}
  </Tag>
}

export function Dynamic({ as: Component, ...props }) {
  return <Component {...props} />
}

export function useCurrency() {
  const { currency } = useUi()
  return {
    currencySymbol: { value: currency },
    formatPrice: amount => amount == null ? '—' : currency + Number(amount).toFixed(2),
  }
}

export function useTheme() {
  return { isDark: { value: useUi().theme === 'dark' } }
}

export function useSiteConfigStore() {
  const { siteName, config } = useUi()
  return {
    siteName,
    loaded: Boolean(config),
    paymentConfigured: config?.payment_configured === true,
    fossbilling: config?.fossbilling ?? { enabled: false, url: '' },
  }
}

export function useAuthStore() {
  const { session, signIn } = useUi()
  return { user: session?.user, fetchProfile: () => signIn(localStorage.getItem('token')) }
}
