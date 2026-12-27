import { CircleAlert, RefreshCw } from 'lucide-react'
import { useUi } from '@/components/providers'
import styles from './workspace-polish.module.css'

// A network failure is not an empty result or a confirmed zero.
export default function LoadFailure({ retry, compact = false }) {
  const { t } = useUi()
  return <div className={styles.failure} data-compact={compact || undefined}>
    <div className={styles.failureCopy} role="alert">
      <CircleAlert size={20} strokeWidth={1.6} aria-hidden />
      <div>
        <strong>{t('暂时无法加载数据', 'Could not load data')}</strong>
        <p>{t('请稍后重试，不代表没有数据。', 'Try again in a moment. The data is unavailable, not empty.')}</p>
      </div>
    </div>
    <button type="button" className="button button-quiet" onClick={retry}>
      <RefreshCw size={15} aria-hidden />{t('重新加载', 'Retry')}
    </button>
  </div>
}
