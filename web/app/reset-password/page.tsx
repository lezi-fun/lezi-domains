import { PasswordForm } from '@/components/account'

export default async function ResetPasswordPage({ searchParams }: { searchParams: Promise<Record<string, string | string[] | undefined>> }) {
  const { token } = await searchParams
  return <PasswordForm reset token={typeof token === 'string' ? token : undefined} />
}
