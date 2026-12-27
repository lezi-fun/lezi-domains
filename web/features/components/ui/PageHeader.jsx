import styles from './workspace-polish.module.css'
import { usePathname } from 'next/navigation'
import { adminTitleName, SharedText } from '@/components/shared-element'

export default function PageHeader({ eyebrow, title, description, actions }) {
  const name = adminTitleName(usePathname())
  return <div className={'view-heading ' + styles.heading}>
    <div>
      {eyebrow && <p className="y-eyebrow">{eyebrow}</p>}
      <h1>{name ? <SharedText name={name}>{title}</SharedText> : title}</h1>
      {description && <p className="view-description">{description}</p>}
    </div>
    {actions && <div className="view-actions">{actions}</div>}
  </div>
}
