'use client'

import NextLink, { useLinkStatus } from 'next/link'
import type { ComponentProps } from 'react'
import { createPortal } from 'react-dom'

// Next clears pending on commit or cancellation. Keep the progress line out
// of the transitioning view, including when the mobile drawer closes.
function Pending() {
  const { pending } = useLinkStatus()
  return pending ? createPortal(<div className="route-progress" aria-hidden />, document.body) : null
}

export default function Link({ children, ...props }: ComponentProps<typeof NextLink>) {
  return <NextLink {...props}>{children}<Pending /></NextLink>
}
