import styles from './workspace-polish.module.css'
import { Inbox } from 'lucide-react'

export default function EmptyState({ title, description, children }) {
  return <div className={'view-empty ' + styles.empty}>
    <div><Inbox size={25} strokeWidth={1.6} aria-hidden /></div>
    <h3>{title}</h3>
    {description && <p>{description}</p>}
    {children}
  </div>
}
