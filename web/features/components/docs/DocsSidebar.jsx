'use client'

import Link from '@/components/route-link'
import { observer } from 'mobx-react-lite'
import clsx from 'clsx'
import { derived, useRoute, useI18n } from '@/features/hooks'
export default observer(function DocsSidebar(props) {
  const { groups = [], policies = null, loading = false, failed = false } = props
  const { t } = useI18n()
  const route = useRoute()
  const allGroups = derived(() => (props.policies ? [...props.groups, props.policies] : props.groups))
  const isActive = (item) => route.path === item.to
  return (
    <>
      <nav aria-label={t('docs.nav')} className="flex flex-col gap-6 text-sm leading-5">
        {loading && !groups.length ? (
          <div aria-hidden="true" className="flex flex-col gap-2 px-3">
            <span className="h-3 w-20 rounded-sm bg-y-surface-2" />
            {(
              Array.from(
                {
                  length: 5,
                },
                (_, i) => i + 1,
              ) ?? []
            ).map((n) => (
              <span key={n} className="h-4 rounded-sm bg-y-surface" />
            ))}
          </div>
        ) : null}
        {failed && !groups.length ? (
          <div className="flex flex-col items-start gap-2 px-3 text-y-faint">
            <span>{t('docs.pagesUnavailable')}</span>
            <button
              type="button"
              onClick={($event) => {
                props.onRetry()
              }}
              className="text-y-mint-text hover:underline"
            >
              {t('docs.retry')}
            </button>
          </div>
        ) : null}
        {(allGroups.value ?? []).map((group) => (
          <div key={group.key} className="flex flex-col gap-0.5">
            <div className="px-3 pb-1.5 font-mono text-[11px] uppercase tracking-[0.1em] text-y-faint">
              {group.label}
            </div>
            {(group.items ?? []).map((item) => (
              <Link
                key={item.to}
                href={item.to}
                aria-current={isActive(item) ? 'page' : undefined}
                className={clsx('docs-side-link', {
                  'is-active': isActive(item),
                })}
              >
                {item.title}
              </Link>
            ))}
          </div>
        ))}
      </nav>
    </>
  )
})
