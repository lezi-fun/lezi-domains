export type Locale = 'zh-CN' | 'en-US'

export interface User {
  id: number
  username: string
  domain_quota: number
  user_level: string
  is_admin: boolean
}

export interface RootDomain {
  id: number
  domain: string
  is_free: boolean
  min_length: number
  max_length: number
  min_user_level?: string
  price_per_year?: number
  lifetime_price?: number
  provider?: string
  registrar_digest?: string
  provider_name?: string
  description?: string
}

export interface Domain {
  id: number
  full_domain: string
  status: string
  expires_at: string
  is_lifetime?: boolean
  nameservers: string
  use_default_nameservers: boolean
  dns_synced: boolean
  dns_reconciliation?: "domain_cleanup_unconfirmed" | "delegation_unconfirmed" | "parent_acknowledged_child_sync_pending"
}

// The timestamp fallback also supports responses from older API instances.
export function isLifetime(domain: Pick<Domain, 'expires_at' | 'is_lifetime'>) {
  return domain.is_lifetime ?? domain.expires_at?.startsWith('9999-')
}

export const sessionExpired = 'feok-session-expired'

export class ApiError extends Error {
  constructor(public status: number, public data: { error?: string; code?: string; requires_payment?: boolean }) {
    super(data.error || `HTTP ${status}`)
  }
}

export async function api<T>(
  path: string,
  options: {
    method?: string
    body?: unknown
    token?: string
    authenticated?: boolean
    signal?: AbortSignal
  } = {},
): Promise<T> {
  const storedToken = options.authenticated ? localStorage.getItem('token') : null
  const token = options.token ?? storedToken
  const headers = new Headers({
    Accept: 'application/json',
    'Accept-Language': localStorage.getItem('locale') || document.documentElement.lang || 'zh-CN',
  })
  if (token) headers.set('Authorization', `Bearer ${token}`)
  if (options.body !== undefined) headers.set('Content-Type', 'application/json')

  const response = await fetch('/api' + path, {
    method: options.method ?? 'GET',
    body: options.body === undefined ? undefined : JSON.stringify(options.body),
    headers,
    cache: 'no-store',
    signal: options.signal,
  })
  const data = await response.json().catch(() => null)
  if (!response.ok) {
    if (response.status === 401 && storedToken && storedToken === localStorage.getItem('token')) {
      localStorage.removeItem('token')
      window.dispatchEvent(new Event(sessionExpired))
    }
    throw new ApiError(response.status, data ?? {})
  }
  return data as T
}

export function errorText(error: unknown, fallback: string) {
  return error instanceof ApiError && error.data.error ? error.data.error : fallback
}

const uiVersion = process.env.NEXT_PUBLIC_FEOK_UI_VERSION || 'dev'
export const dashboardHref = '/dashboard?v=' + encodeURIComponent(uiVersion)

export function localReturnPath(value: string | undefined | null) {
  if (!value?.startsWith('/') || value.startsWith('//') || value.includes('\\') || /[\u0000-\u0020]/.test(value)) {
    return dashboardHref
  }
  // An older tab can leave an unversioned or previous-build return URL in sessionStorage.
  if (/^\/dashboard\/?(?:[?#]|$)/.test(value)) {
    const url = new URL(value, 'https://local.invalid')
    url.searchParams.set('v', uiVersion)
    return '/dashboard' + url.search + url.hash
  }
  return value
}
