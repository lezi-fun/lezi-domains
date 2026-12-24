'use client'

import { observer } from 'mobx-react-lite'
import clsx from 'clsx'
import { useBox, derived, useWatch } from '@/features/hooks'
export default observer(function SponsorLogo(props) {
  const { src = '', name = '', small = false } = props
  const failed = useBox(false)
  useWatch(
    () => props.src,
    () => {
      failed.value = false
    },
  )
  const monogram = derived(() => {
    const name = (props.name || '').trim()
    if (!name) return '?'
    const first = Array.from(name)[0]
    // Han and other non-Latin scripts read better as a single glyph than as initials.
    if (!/[a-z0-9]/i.test(first)) return first
    const words = name.split(/[\s._-]+/).filter(Boolean)
    const letters = words.length > 1 ? words[0][0] + words[1][0] : name.slice(0, 2)
    return letters.toUpperCase()
  })
  return (
    <>
      {src && !failed.value ? (
        <img
          src={src}
          alt={name}
          loading="lazy"
          decoding="async"
          referrerPolicy="no-referrer"
          onError={($event) => {
            failed.value = true
          }}
          className="h-full w-auto max-w-full object-contain object-left"
        />
      ) : (
        <span
          role="img"
          aria-label={name}
          className={clsx(
            'sponsor-monogram inline-flex h-full max-h-full aspect-square items-center justify-center rounded-md border font-mono font-semibold uppercase text-y-mint-text',
            small ? 'text-xs' : 'text-lg',
          )}
        >
          {monogram.value}
        </span>
      )}
    </>
  )
})
