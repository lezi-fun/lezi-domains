import { Login } from '@/components/account'

export default async function RegisterPage({ searchParams }: { searchParams: Promise<Record<string, string | string[] | undefined>> }) {
  const { next } = await searchParams
  return <Login register next={typeof next === 'string' ? next : undefined} />
}
