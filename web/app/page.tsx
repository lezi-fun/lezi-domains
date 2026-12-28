import { Home } from '@/components/home'

import { WebsiteData } from '@/components/public-search'
import { staticMeta } from '@/lib/seo'

export async function generateMetadata({ searchParams }: { searchParams: Promise<Record<string, unknown>> }) {
  const p = await searchParams
  return staticMeta('/', !('subdomain' in p || 'root_domain_id' in p))
}

export default async function HomePage({ searchParams }: { searchParams: Promise<Record<string, string | string[] | undefined>> }) {
  const { subdomain, root_domain_id: root } = await searchParams
  const name = typeof subdomain === 'string' ? subdomain : ''
  const suffix = typeof root === 'string' ? root : ''
  return <><WebsiteData /><Home key={name + '.' + suffix} initialName={name} initialRoot={suffix} /></>
}
