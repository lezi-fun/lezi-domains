import { publicOrigin, siteIdentity } from '@/lib/seo'

// Never use a slug, user name, search query or raw HTML as structured data.
export function WebsiteData() {
  const origin = publicOrigin()
  if (!origin) return null
  const { name, description } = siteIdentity()
  const json = JSON.stringify({ '@context': 'https://schema.org', '@type': 'WebSite',
    '@id': origin + '/#website', url: origin + '/', name, inLanguage: 'zh-CN', ...(description && { description }),
  }).replace(/</g, '\\u003c')
  return <script type="application/ld+json" dangerouslySetInnerHTML={{ __html: json }} />
}

// Visible, escaped first paint until the interactive page mounts. Same output
// for visitors and crawlers; do not render unsanitized CMS Markdown as HTML.
export function PublicIntro({ title, description }: { title: string, description: string }) {
  return <article className="y-container py-14 sm:py-16"><h1 className="y-h1">{title}</h1>
    {description && <p className="y-lead mt-4">{description}</p>}</article>
}
