'use client'

import { observer } from 'mobx-react-lite'
import clsx from 'clsx'
import { derived } from '@/features/hooks'
export default observer(function StatusDot(props) {
  const { tone = 'muted', label = '' } = props
  const dotClass = derived(
    () =>
      ({
        ok: 'bg-y-mint',
        warn: 'bg-y-warn',
        danger: 'bg-y-danger',
        info: 'bg-y-info',
        muted: 'bg-y-faint',
      })[tone],
  )
  const textClass = derived(
    () =>
      ({
        ok: 'text-y-text',
        warn: 'text-y-warn',
        danger: 'text-y-danger-text',
        info: 'text-y-info',
        muted: 'text-y-muted',
      })[tone],
  )
  return (
    <>
      <span className={clsx('inline-flex items-center gap-2 text-sm', textClass.value)}>
        <span aria-hidden="true" className={clsx('y-dot', dotClass.value)} />
        {props.children ?? label}
      </span>
    </>
  )
})
