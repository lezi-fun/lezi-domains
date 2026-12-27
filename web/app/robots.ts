import type { MetadataRoute } from 'next'
import { publicOrigin } from '@/lib/seo'

export const dynamic = 'force-dynamic'
export default function robots(): MetadataRoute.Robots {
  const origin = publicOrigin()
  return origin ? {
    rules: { userAgent: '*', allow: '/', disallow: ['/api/', '/health'] },
    sitemap: origin + '/sitemap.xml',
  } : { rules: { userAgent: '*', disallow: '/' } }
}
