import View from '@/features/views/Announcements'
import Portal from '@/features/Portal'

import { publicPages, staticMeta } from '@/lib/seo'
import { PublicIntro } from '@/components/public-search'

export const generateMetadata = () => staticMeta('/announcements')

export default function Page() {
  return <Portal kind="site" publicIntro={<PublicIntro title={publicPages['/announcements'][0]} description={publicPages['/announcements'][1]} />}><View /></Portal>
}
