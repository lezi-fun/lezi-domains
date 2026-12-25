'use client'

import { PreviewProvider } from './shared-element'
import { usePathname } from 'next/navigation'
import { useLayoutEffect, useRef, ViewTransition, type ReactNode } from 'react'
import { attachGlassMotion } from '@/lib/glass-motion'

function historyIndex() {
  // Older browsers can still infer a return to a parent from the two paths.
  return (window as Window & { navigation?: { currentEntry?: { index: number } } })
    .navigation?.currentEntry?.index
}

function inAdmin(path: string) {
  return path === '/admin' || path.startsWith('/admin/')
}

function isDetail(parent: string, child: string) {
  if (parent === '/') return child.startsWith('/whois/') || child === '/checkout'
  // The admin overview and its siblings are at the same level in the sidebar.
  return parent !== '/admin' && child.startsWith(parent + '/')
}

function direction(from: string, to: string, back: boolean) {
  if (from === '/auth/callback' || to === '/auth/callback') return 'auth'
  if (back || isDetail(to, from)) return 'back'
  if (isDetail(from, to)) return 'detail'
  return 'switch'
}

// This component lives in the root layout. Only the view under the main landmark
// participates in a route transition. Query edits keep focus and form state.
export function RouteViewport({ children }: { children: ReactNode }) {
  const path = usePathname()
  const previous = useRef<{ path: string; index?: number } | null>(null)
  const main = useRef<HTMLElement>(null)
  const page = useRef<HTMLDivElement>(null)

  // Bind before the transition reveals the incoming page. Passive effects
  // can run after its first hover and clear an already active reflection.
  useLayoutEffect(() => {
    if (main.current) return attachGlassMotion(main.current)
  }, [path])

  useLayoutEffect(() => {
    const from = previous.current
    const index = historyIndex()
    previous.current = { path, index }
    const viewport = main.current
    const node = page.current
    if (!from || path === from.path || !viewport || !node) return

    const back = index != null && from.index != null && index < from.index
    viewport.dataset.motion = direction(from.path, path, back)
    // Admin pages use a local entrance on their own content. The outer frame
    // stays live even when the data arrives late or navigation is interrupted.
    const adminStep = inAdmin(from.path) && inAdmin(path)
    if (adminStep) {
      const shared = path === '/admin' || from.path === '/admin' || isDetail(path, from.path) || isDetail(from.path, path)
      viewport.dataset.adminStep = shared ? 'shared' : 'sibling'
      return
    }
    delete viewport.dataset.adminStep

    // History navigation and browsers without native transitions can commit
    // synchronously. Animate once, without taking a snapshot or delaying input.
    if (node.style.viewTransitionName || window.matchMedia('(prefers-reduced-motion: reduce)').matches) return
    if (CSS.supports('selector(:active-view-transition)') && document.documentElement.matches(':active-view-transition')) return
    node.dataset.arrive = ''
    const finish = (event: AnimationEvent) => {
      if (event.target === node && event.animationName === 'page-fallback') clear()
    }
    function clear() {
      if (!node) return
      delete node.dataset.arrive
      node.removeEventListener('animationend', finish)
      node.removeEventListener('animationcancel', finish)
    }
    node.addEventListener('animationend', finish)
    node.addEventListener('animationcancel', finish)
    return clear
  }, [path])

  return <main id="main-content" ref={main}>
    <PreviewProvider path={path}>
      <ViewTransition key={inAdmin(path) ? '/admin' : path} name="feok-page" update="none">
        <div ref={page} className="page-arrival">{children}</div>
      </ViewTransition>
    </PreviewProvider>
  </main>
}
