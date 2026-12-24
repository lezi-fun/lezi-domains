'use client'

import { createContext, useContext, useLayoutEffect, useMemo, ViewTransition, type ReactNode } from 'react'
import { useUi } from './providers'
import type { Domain } from '@/lib/api'

// A matched pair alone gets a separate snapshot. Other list rows stay in
// the page image, including during filtering, theme changes and data refresh.
export function SharedText({ name, children }: { name: string; children: ReactNode }) {
  return <ViewTransition name={`feok-${name}`} default="none" share="feok-shared">
    <span className="shared-text">{children}</span>
  </ViewTransition>
}

export function adminTitleName(path: string) {
  const section = /^\/admin\/([a-z-]+)$/.exec(path)?.[1]
  return section && `admin-${section}`
}

type DomainLabel = Pick<Domain, 'id' | 'full_domain' | 'status' | 'is_lifetime' | 'expires_at'>
type RootLabel = {
  id: number; domain: string; description?: string; registration_count: number; priority: number
  is_active: boolean; is_hot?: boolean; is_new?: boolean; use_default_nameservers?: boolean
  is_free: boolean; price_per_year?: number; lifetime_price?: number
}
type Previews = {
  roots?: RootLabel[]
  domains?: DomainLabel[]
  announcements?: {
    id: number; title: string; type: string; content: string; priority: number
    created_at: string; published_at?: string; author_name?: string; views?: number
  }[]
  search?: { label: string; rootId: number; fullDomain: string }
}

const PreviewContext = createContext<Previews | null>(null)

// React captures the next screen before its API response can render. Keep
// presentation data only while moving between related screens in this session.
function family(path: string) {
  if (path === '/admin/root-domains' || path.startsWith('/admin/root-domains/')) return 'roots'
  if (path === '/dashboard' || path === '/domains') return 'domains'
  if (path === '/announcements' || path.startsWith('/announcements/')) return 'announcements'
  if (path === '/' || path === '/checkout' || path.startsWith('/whois/')) return 'search'
  return null
}

export function PreviewProvider({ path, children }: { path: string; children: ReactNode }) {
  const { session } = useUi()
  const group = family(path)
  const previews = useMemo<Previews>(() => ({}), [group, session])
  return <PreviewContext.Provider value={previews}>{children}</PreviewContext.Provider>
}

// Read once per incoming screen. Publishing a preview must never cause the
// outgoing screen to render again or alter the authoritative API data.
export function usePreview<K extends keyof Previews>(key: K, current?: Previews[K]) {
  const previews = useContext(PreviewContext)
  const incoming = useMemo(() => previews?.[key], [key, previews])
  useLayoutEffect(() => {
    if (previews && current !== undefined) previews[key] = current
  }, [previews, key, current])
  return incoming
}

export function useDomainPreview(domains?: Domain[]) {
  const labels = useMemo(() => domains?.map(({ id, full_domain, status, expires_at, is_lifetime }) =>
    ({ id, full_domain, status, expires_at, is_lifetime })), [domains])
  return usePreview('domains', labels)
}

// Keep the table geometry on return, without caching credentials or settings.
export function useRootPreview(roots?: RootLabel[]) {
  const labels = useMemo(() => roots?.map(root => ({
    id: root.id, domain: root.domain, description: root.description,
    registration_count: root.registration_count, priority: root.priority,
    is_active: root.is_active, is_hot: root.is_hot, is_new: root.is_new,
    use_default_nameservers: root.use_default_nameservers, is_free: root.is_free,
    price_per_year: root.price_per_year, lifetime_price: root.lifetime_price,
  })), [roots])
  return usePreview('roots', labels)
}
