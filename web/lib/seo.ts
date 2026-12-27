import 'server-only'
import { cache } from 'react'
import { connection } from 'next/server'
import type { Metadata } from 'next'

// Explicit opt-in: neither a Host/X-Forwarded-Host header nor a preview URL
// can become the origin used in canonical links, structured data or a sitemap.
export function publicOrigin(): string | undefined {
  if (process.env.FEOK_INDEXING === 'off') return
  try {
    const u = new URL(process.env.FRONTEND_URL || '')
    if (u.protocol !== 'https:' || u.username || u.password || u.pathname !== '/' || u.search || u.hash ||
      !u.hostname.includes('.') || /(?:^|\.)(?:localhost|internal|local|test|invalid)$/.test(u.hostname) ||
      /^[\d.]+$/.test(u.hostname) || u.hostname.includes(':')) return
    return u.origin
  } catch { return }
}

export const publicPages = {
  '/': ['二级域名注册与 DNS 管理', '为个人网站、演示或开源项目查找二级域名，连接你的主机并管理 DNS 记录。'],
  '/announcements': ['站点公告', '查看服务公告、功能更新与维护通知。'],
  '/acceptable-use': ['可接受使用政策', '了解本站域名的使用规则、禁止行为与违规处理方式。'],
  '/status': ['服务状态', '查看域名平台的服务状态与可用性信息。'],
  '/sponsor': ['赞助与支持', '了解站点的支持者与赞助方式。'],
  '/report': ['举报滥用', '通过站点的举报渠道提交域名滥用线索。'],
} as const
export type PublicPath = keyof typeof publicPages
export const noIndex: Metadata['robots'] = { index: false, follow: false }

export function plain(value: unknown, max: number) {
  if (typeof value !== 'string') return ''
  return Array.from(value.slice(0, 12000)
    .replace(/<script\b[^>]*>[\s\S]*?<\/script>/gi, ' ').replace(/<style\b[^>]*>[\s\S]*?<\/style>/gi, ' ')
    .replace(/<[^>]{1,1000}>/g, ' ').replace(/!\[[^\]]*\]\([^)]*\)/g, ' ')
    .replace(/\[([^\]]+)\]\([^)]*\)/g, '$1').replace(/(?:^|\n)#{1,6}\s+/g, ' ')
    .replace(/[`*_]/g, '').replace(/\s+/g, ' ').trim()).slice(0, max).join('')
}

export function siteIdentity() {
  return { name: plain(process.env.SITE_NAME, 90) || '乐子Domain', description: plain(process.env.SITE_DESCRIPTION, 160) }
}

export function publicMeta(path: string, heading: string, description: string, indexable = true, type: 'website' | 'article' = 'website'): Metadata {
  const origin = publicOrigin(), { name } = siteIdentity()
  const title = heading + ' · ' + name
  const canonical = origin && origin + path
  return {
    title: { absolute: title }, description,
    robots: indexable && origin ? { index: true, follow: true } : noIndex,
    ...(canonical && {
      alternates: { canonical }, openGraph: { type, title, description, url: canonical, siteName: name, locale: 'zh_CN',
        images: [{ url: origin + '/og-image-1200x630.png', width: 1200, height: 630, alt: name }] },
      twitter: { card: 'summary_large_image', title, description, images: [origin + '/og-image-1200x630.png'] },
    }),
  }
}

export async function staticMeta(path: PublicPath, indexable = true) {
  await connection() // resolve deployment values at request time, never bake a staging host into the image
  const [title, fallback] = publicPages[path]
  return publicMeta(path, title, (path === '/' && siteIdentity().description) || fallback, indexable)
}

export function validSlug(s: unknown): s is string {
  return typeof s === 'string' && s.length > 0 && s.length <= 200 && s !== '.' && s !== '..' && !/[\u0000-\u001f\u007f/\\?#%]/.test(s)
}
export const validID = (id: string) => /^[1-9]\d{0,15}$/.test(id) && Number.isSafeInteger(Number(id))

// Only fixed, anonymous Go public endpoints; no request cookies/headers, no
// redirected requests, no install-time website access. Memoized per render only.
const publicJSON = cache(async (path: string): Promise<{ status: number, data?: any }> => {
  try {
    const origin = new URL(process.env.FEOK_API_ORIGIN || 'http://127.0.0.1:18000')
    if (!['http:', 'https:'].includes(origin.protocol) || origin.username || origin.password ||
      origin.pathname !== '/' || origin.search || origin.hash) return { status: 503 }
    const res = await fetch(origin.origin + '/api/public/' + path, {
      cache: 'no-store', credentials: 'omit', redirect: 'error', headers: { Accept: 'application/json' },
      signal: AbortSignal.timeout(2500),
    })
    if (!res.ok) { await res.body?.cancel(); return { status: res.status } }
    if (!res.headers.get('content-type')?.toLowerCase().includes('application/json') || !res.body) { await res.body?.cancel(); return { status: 503 } }
    const reader = res.body.getReader(), chunks: Uint8Array[] = []
    let size = 0
    for (;;) {
      const { done, value } = await reader.read()
      if (done) break
      size += value.length
      if (size > 2 * 1024 * 1024) { await reader.cancel(); return { status: 503 } }
      chunks.push(value)
    }
    return { status: 200, data: JSON.parse(Buffer.concat(chunks).toString('utf8')) }
  } catch { return { status: 503 } }
})

export const publishedEntry = cache(async (kind: 'pages' | 'announcements', key: string) => {
  await connection()
  if (!(kind === 'pages' ? validSlug(key) : validID(key))) return { status: 404 } as const
  const { status, data } = await publicJSON(kind + '/' + encodeURIComponent(key) + (kind === 'announcements' ? '?preview=1' : ''))
  if (status !== 200) return { status } as const
  if (!data || typeof data !== 'object' || data.is_published !== true ||
      (kind === 'pages' ? data.slug !== key : String(data.id) !== key) || !plain(data.title, 100)) return { status: 404 } as const
  const title = plain(data.title, 100), excerpt = plain(data.content, 500)
  return { status, title, excerpt, path: '/' + kind + '/' + encodeURIComponent(key) } as const
})

export const sitemapContent = cache(async () => {
  const { data } = await publicJSON('search-entries')
  return Array.isArray(data?.entries) ? data.entries.slice(0, 10000).flatMap((row: any) => {
    if (!row || typeof row !== 'object') return []
    const path = row.kind === 'pages' && validSlug(row.key) ? '/pages/' + encodeURIComponent(row.key)
      : row.kind === 'announcements' && typeof row.key === 'string' && validID(row.key) ? '/announcements/' + row.key : null
    if (!path) return []
    const date = typeof row.updated_at === 'string' ? new Date(row.updated_at) : undefined
    return [{ path, lastModified: date && Number.isFinite(date.getTime()) ? date : undefined }]
  }) : []
})
