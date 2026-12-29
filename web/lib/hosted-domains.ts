'use client'

import { useJson } from './client'

export type HostedZone = { id: number; name: string; state: string; created_at?: string; delegation_target?: 'parent_dns' | 'registrar' }
export type HostedSummary = {
  id: string; full_domain: string; status: 'hosted_ready' | 'hosted_pending' | 'hosted_deleting'
  hosted: HostedZone; registered_at?: string
}

// Both DB tables have independent numeric primary keys. A hosted row must
// never be handed to the registration/renewal/transfer/NS-edit endpoints.
export const hostedKey = (id: number) => 'hosted-' + id
export const hostedHref = (id: number) => '/domains?d=' + encodeURIComponent(hostedKey(id))
export function useHostedInventory(signedIn: boolean) {
  const r = useJson<{enabled:boolean;domains:HostedZone[]}>(signedIn ? '/external-domains?view=inventory' : null, true)
  const zones = r.data?.domains
  const rows: HostedSummary[] = (Array.isArray(zones) ? zones : []).map(zone => ({
    id: hostedKey(zone.id), full_domain: zone.name, registered_at: zone.created_at,
    status: zone.state === 'ready' ? 'hosted_ready' : zone.state === 'deleting' ? 'hosted_deleting' : 'hosted_pending', hosted: zone,
  }))
  return {...r, rows}
}
