import { LoaderCircle } from 'lucide-react'

export default function YLoader({ label, size = 32, compact, className = '' }) {
  return <div className={'view-loader ' + (compact ? 'compact ' : '') + className} role="status">
    <LoaderCircle size={Math.min(size, 36)} strokeWidth={1.7} aria-hidden />
    {label && <span>{label}</span>}
  </div>
}
