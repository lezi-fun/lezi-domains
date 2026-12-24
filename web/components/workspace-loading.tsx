import Image from 'next/image'
import mark from '../public/brand/lezidomain-mark.png'

export function WorkspaceLoading({ label }: { label: string }) {
  return <div className="workspace-start container" role="status">
    <div className="workspace-start-card">
      <div className="workspace-start-mark" aria-hidden="true">
        <Image src={mark} width={38} height={38} alt="" unoptimized />
      </div>
      <p>{label}</p>
      <div className="workspace-start-track" aria-hidden="true" />
    </div>
  </div>
}
