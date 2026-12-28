import { Blocks, Globe2, KeyRound, ListTree, Radio } from 'lucide-react'
import './resource-pending.css'

type Resource = 'zones' | 'scan' | 'records' | 'keys' | 'modules' | 'context'
const symbols = { zones: Globe2, scan: Radio, records: ListTree, keys: KeyRound, modules: Blocks, context: Globe2 }

/** Mounted only for a pending request. All shapes are inert, never a percentage or a clock. */
export function ResourcePending({kind, label, hint}: {kind: Resource; label: string; hint?: string}) {
  const Symbol = symbols[kind]
  return <div className={'resource-pending resource-pending--'+kind} role="status" aria-live="polite">
    <span className="resource-signal" aria-hidden="true"><Symbol size={20} strokeWidth={1.6}/></span>
    <div className="resource-pending-copy"><strong>{label}</strong>{hint&&<p>{hint}</p>}</div>
    {kind !== 'scan' && kind !== 'context' && <div className="resource-ghosts" aria-hidden="true"><i/><i/><i/></div>}
  </div>
}
