'use client'

import { observer } from 'mobx-react-lite'
import { useBox, derived } from '@/features/hooks'
export default observer(function UserAvatar(props) {
  const { src = '', name = '', size = 32 } = props
  const failed = useBox(false)
  const initials = derived(() => (props.name || '?').trim().slice(0, 2))
  return (
    <>
      <span
        style={{
          width: size + 'px',
          height: size + 'px',
          fontSize: Math.round(size * 0.4) + 'px',
        }}
        className={
          'inline-flex shrink-0 items-center justify-center overflow-hidden rounded-full border border-y-line bg-y-surface-2 font-mono font-medium uppercase text-y-mint-text'
        }
      >
        {src && !failed.value ? (
          <img
            src={src}
            alt={name}
            onError={($event) => {
              failed.value = true
            }}
            className="h-full w-full object-cover"
          />
        ) : (
          <span>{initials.value}</span>
        )}
      </span>
    </>
  )
})
