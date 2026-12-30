import { randomUUID } from 'node:crypto'
import type { NextConfig } from 'next'

function origin(value: string) {
  const url = new URL(value)
  if (!['http:', 'https:'].includes(url.protocol) || url.username || url.password || url.pathname !== '/' || url.search || url.hash) {
    throw new Error('FEOK upstream settings must be HTTP origins without credentials or paths.')
  }
  return url.origin
}

const api = origin(process.env.FEOK_API_ORIGIN || 'http://127.0.0.1:18000')
const deploymentId = process.env.NEXT_DEPLOYMENT_ID || randomUUID().slice(0, 12)
const noStore = [
  { key: 'Cache-Control', value: 'private, no-store, max-age=0, must-revalidate' },
  { key: 'CDN-Cache-Control', value: 'no-store' },
]
const noIndex = { key: 'X-Robots-Tag', value: 'noindex, nofollow' }
const config: NextConfig = {
  output: 'standalone',
  // Keep route responses and static asset requests on the same build.
  deploymentId,
  env: { NEXT_PUBLIC_FEOK_UI_VERSION: deploymentId, FEOK_UPLOAD_API_ORIGIN: api },
  turbopack: { root: process.cwd() },
  poweredByHeader: false,
  devIndicators: false,
  agentRules: false,
  experimental: { agentUpgrade: false },
  async headers() {
    // Apply to both HTML and App Router requests. Keep fingerprinted assets immutable.
    return [
      {
        source: '/:section(auth|login|register|forgot-password|reset-password|verify-email|dashboard|domains|pending-domains|checkout|payment|orders|coupons|activity|invitations|plugins|profile|admin|external-domains|dns-keys)/:path*',
        headers: [...noStore, noIndex],
      },
      { source: '/api/auth/:path*', headers: noStore },
      { source: '/api/:path*', headers: [noIndex] },
      { source: '/:section(whois|domain-health|health)/:path*', headers: [noIndex] },
      { source: '/auth/callback', headers: [{ key: 'Referrer-Policy', value: 'no-referrer' }] },
      { source: '/activity/github/callback', headers: [...noStore, noIndex, { key: 'Referrer-Policy', value: 'no-referrer' }] },
      {
        source: '/:section(acceptable-use|announcements|docs|domain-health|report|sponsor|status)',
        headers: [{ key: 'Cache-Control', value: 'public, max-age=0, must-revalidate' }],
      },
    ]
  },
  async rewrites() {
    return {
      beforeFiles: [
        // Leave only the exact install/list route to its bounded streaming
        // handler. Do not raise Next's replay buffer for all API requests.
        { source: '/api/:path((?!admin/wasm-plugins/?$).*)', destination: `${api}/api/:path*` },
        { source: '/health', destination: `${api}/health` },
      ],
      afterFiles: [],
      fallback: [],
    }
  },
}

export default config
