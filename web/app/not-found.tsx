'use client'

import Link from '@/components/route-link'
import { Compass } from 'lucide-react'
import { useUi } from '@/components/providers'

export default function NotFound() {
  const { t } = useUi()
  return <section className="container account-shell">
    <div className="panel view-empty">
      <div><Compass size={26} aria-hidden /></div>
      <h1>{t('没有找到这个页面', 'Page not found')}</h1>
      <p>{t('请检查网址，或回到首页查找域名。', 'Check the URL or return home to find a domain.')}</p>
      <Link className="button button-primary" href="/">{t('回到首页', 'Back home')}</Link>
    </div>
  </section>
}
