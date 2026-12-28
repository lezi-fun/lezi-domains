import View from '@/features/views/Sponsor'
import Portal from '@/features/Portal'

import { publicPages, staticMeta } from '@/lib/seo'
import { PublicIntro } from '@/components/public-search'

export const generateMetadata = () => staticMeta('/sponsor')

export default function Page() {
  return <Portal kind="site" publicIntro={<PublicIntro title={publicPages['/sponsor'][0]} description={publicPages['/sponsor'][1]} />}><View /></Portal>
}
