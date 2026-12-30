import ActivityGitHubCallback from '@/features/views/ActivityGitHubCallback'

export const metadata = { referrer: 'no-referrer', robots: { index: false, follow: false } }
export const dynamic = 'force-dynamic'
export default function Page() {
  return <ActivityGitHubCallback />
}
