import { VerifyEmail } from '@/components/account'

export default async function VerifyEmailPage({ searchParams }: { searchParams: Promise<Record<string, string | string[] | undefined>> }) {
  const { token } = await searchParams
  return <VerifyEmail token={typeof token === 'string' ? token : undefined} />
}
