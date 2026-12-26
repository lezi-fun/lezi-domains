import { Login } from '@/components/account'

export default async function LoginPage({ searchParams }: { searchParams: Promise<Record<string, string | string[] | undefined>> }) {
  const params = await searchParams
  return <Login oauthError={typeof params.error === 'string' ? params.error : undefined} next={typeof params.next === 'string' ? params.next : undefined} />
}
