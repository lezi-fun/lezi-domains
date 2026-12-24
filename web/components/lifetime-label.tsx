'use client'

import { Infinity as Infinite } from 'lucide-react'
import { useUi } from './providers'

export function LifetimeLabel() {
  const { t } = useUi()
  return <span className="lifetime-label"><Infinite size={16} strokeWidth={2} aria-hidden />{t('永久', 'Lifetime')}</span>
}
