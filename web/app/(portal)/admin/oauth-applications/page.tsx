import Portal from '@/features/Portal'
import { AdminOAuthApplications } from '@/components/admin-oauth-applications'

export default function Page() {
  return <Portal kind="admin"><AdminOAuthApplications /></Portal>
}
