import { ArrowLeft, ChevronRight } from 'lucide-react'
import './workspace-direction.css'

export function WorkspaceDirection({back = false}: {back?: boolean}) {
  const Icon = back ? ArrowLeft : ChevronRight
  return <span className={'ws-direction'+(back?' ws-direction--back':'')} aria-hidden="true">
    <Icon size={15} strokeWidth={1.8} />
  </span>
}
