import View from '@/features/views/ReportAbuse'
import Portal from '@/features/Portal'

import { publicPages, staticMeta } from '@/lib/seo'
import { PublicIntro } from '@/components/public-search'

export const generateMetadata = () => staticMeta('/report')

export default function Page() {
  return <Portal kind="site" publicIntro={<PublicIntro title={publicPages['/report'][0]} description={publicPages['/report'][1]} />}><View /></Portal>
}
