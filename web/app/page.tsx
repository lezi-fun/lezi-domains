import { Home } from '@/components/home'

export default async function HomePage({ searchParams }: { searchParams: Promise<Record<string, string | string[] | undefined>> }) {
  const { subdomain, root_domain_id: root } = await searchParams
  const name = typeof subdomain === 'string' ? subdomain : ''
  const suffix = typeof root === 'string' ? root : ''
  return <Home key={name + '.' + suffix} initialName={name} initialRoot={suffix} />
}
