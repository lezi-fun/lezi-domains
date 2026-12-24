import type { ReactNode } from 'react'

// Admin documents must not get the prerendered HTML cache policy.
export const dynamic = 'force-dynamic'

export default function AdminLayout({ children }: { children: ReactNode }) {
  return children
}
