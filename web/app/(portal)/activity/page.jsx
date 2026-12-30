import Portal from '@/features/Portal'
import Activities from '@/features/views/Activities'

export const dynamic = 'force-dynamic'
export default function Page() {
  return <Portal kind="account"><Activities /></Portal>
}
