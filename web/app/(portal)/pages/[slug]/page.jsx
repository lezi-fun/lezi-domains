import { notFound } from 'next/navigation'
import View from '@/features/views/PageView'
import Portal from '@/features/Portal'
import { PublicIntro } from '@/components/public-search'
import { publishedEntry, publicMeta, noIndex } from '@/lib/seo'

export async function generateMetadata({ params }) {
  const entry = await publishedEntry('pages', (await params).slug)
  if (entry.status === 404) return notFound()
  if (!entry.path) return { title: '站点文档', robots: noIndex }
  return publicMeta(entry.path, entry.title, Array.from(entry.excerpt).slice(0, 160).join('') || entry.title, true, 'article')
}

export default async function Page({ params }) {
  const entry = await publishedEntry('pages', (await params).slug)
  if (entry.status === 404) return notFound()
  return <Portal kind="docs" publicIntro={entry.path && <PublicIntro title={entry.title} description={entry.excerpt} />}><View /></Portal>
}
