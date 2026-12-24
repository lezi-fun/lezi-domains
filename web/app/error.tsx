'use client'

import { CircleAlert } from 'lucide-react'
import { useUi } from '@/components/providers'

export default function ErrorPage({ reset }: { reset: () => void }) {
  const { t } = useUi()
  return <section className="container view-empty" role="alert">
    <div><CircleAlert size={26} aria-hidden /></div>
    <h1>{t('页面加载失败', 'Could not load this page')}</h1>
    <button type="button" className="button button-primary" onClick={reset}>{t('重新加载', 'Try again')}</button>
  </section>
}
