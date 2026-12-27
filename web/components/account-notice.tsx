'use client'

import { CheckCircle2, Mail, X } from 'lucide-react'
import { createPortal } from 'react-dom'
import { useEffect, useRef, useState } from 'react'
import { useUi } from './providers'

export type NoticeMessage = { id: number; title: string; detail: string; tone: 'info' | 'success' }
const duration = 4400
const exitDuration = 160

// Informational notices float outside the animated panel. Required verification
// context and actual errors stay in the form after this polite notice expires.
export function AccountNotice({ message, onDismiss }: {
  message: NoticeMessage | null
  onDismiss: (id: number) => void
}) {
  const [mounted, setMounted] = useState(false)
  useEffect(() => { setMounted(true) }, [])
  if (!mounted) return null
  return createPortal(<div className="account-notice-host">
    <div className="sr-only" role="status" aria-live="polite" aria-atomic="true">{message ? message.title + '。' + message.detail : ''}</div>
    {message && <NoticeItem key={message.id} message={message} onDismiss={onDismiss} />}
  </div>, document.body)
}

function NoticeItem({ message, onDismiss }: { message: NoticeMessage; onDismiss: (id: number) => void }) {
  const { t } = useUi()
  const [hovered, setHovered] = useState(false)
  const [focused, setFocused] = useState(false)
  const [leaving, setLeaving] = useState(false)
  const remaining = useRef(duration)
  const dismiss = useRef(onDismiss)
  const focusReturn = useRef<HTMLElement | null>(null)
  useEffect(() => { dismiss.current = onDismiss }, [onDismiss])

  useEffect(() => {
    if (hovered || focused || leaving) return
    const started = performance.now()
    const timer = window.setTimeout(() => setLeaving(true), Math.max(0, remaining.current))
    return () => {
      window.clearTimeout(timer)
      remaining.current = Math.max(0, remaining.current - (performance.now() - started))
    }
  }, [hovered, focused, leaving])
  useEffect(() => {
    if (!leaving) return
    const delay = window.matchMedia('(prefers-reduced-motion: reduce)').matches ? 0 : exitDuration
    const timer = window.setTimeout(() => dismiss.current(message.id), delay)
    return () => window.clearTimeout(timer)
  }, [leaving, message.id])

  return <div className="account-notice" data-tone={message.tone} data-phase={leaving ? 'leaving' : 'visible'}
    onPointerEnter={event => { if (event.pointerType === 'mouse') setHovered(true) }}
    onPointerLeave={() => setHovered(false)} onFocusCapture={event => {
      setFocused(true)
      if (event.relatedTarget instanceof HTMLElement && !event.currentTarget.contains(event.relatedTarget)) focusReturn.current = event.relatedTarget
    }}
    onBlurCapture={event => { if (!event.currentTarget.contains(event.relatedTarget)) setFocused(false) }}>
    <span className="account-notice-icon" aria-hidden="true">{message.tone === 'success' ? <CheckCircle2 size={20} /> : <Mail size={20} />}</span>
    <div className="account-notice-copy"><strong>{message.title}</strong><p>{message.detail}</p></div>
    <button type="button" className="account-notice-close" aria-label={t('关闭提示', 'Dismiss notice')} onClick={event => {
      if (event.detail === 0 && focusReturn.current?.isConnected) focusReturn.current.focus({ preventScroll: true })
      setLeaving(true)
    }}><X size={17} aria-hidden /></button>
  </div>
}
