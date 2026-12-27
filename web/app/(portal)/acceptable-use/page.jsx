import View from '@/features/views/AcceptableUse'
import Portal from '@/features/Portal'

import { publicPages, staticMeta } from '@/lib/seo'
import { PublicIntro } from '@/components/public-search'

export const generateMetadata = () => staticMeta('/acceptable-use')

export default function Page() {
  return <Portal kind="site" publicIntro={<PublicIntro title={publicPages['/acceptable-use'][0]} description={publicPages['/acceptable-use'][1]} />}><View /></Portal>
}
