import View from '@/features/views/Status'
import Portal from '@/features/Portal'

import { publicPages, staticMeta } from '@/lib/seo'
import { PublicIntro } from '@/components/public-search'

export const generateMetadata = () => staticMeta('/status')

export default function Page() {
  return <Portal kind="site" publicIntro={<PublicIntro title={publicPages['/status'][0]} description={publicPages['/status'][1]} />}><View /></Portal>
}
