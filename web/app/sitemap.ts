import type { MetadataRoute } from 'next'
import { publicOrigin, publicPages, sitemapContent } from '@/lib/seo'

export const dynamic = 'force-dynamic'
export default async function sitemap(): Promise<MetadataRoute.Sitemap> {
  const origin = publicOrigin()
  if (!origin) return []
  return [...Object.keys(publicPages).map(path => ({ url: origin + path })),
    ...(await sitemapContent()).map((entry: { path: string, lastModified?: Date }) =>
      ({ url: origin + entry.path, lastModified: entry.lastModified }))]
}
