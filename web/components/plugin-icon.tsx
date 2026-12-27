// Manifest icons are tokens, never markup, data URIs, or untrusted image URLs.
import { Braces, Cloud, CloudCog, Code2, Fingerprint, Globe2, KeyRound, Layers,
  Network, Orbit, Puzzle, Route, ServerCog, ShieldCheck, Sunrise, Waypoints, Workflow } from 'lucide-react'

const symbols = {
  globe: Globe2, network: Network, server: ServerCog, cloud: Cloud, shield: ShieldCheck,
  key: KeyRound, layers: Layers, orbit: Orbit, puzzle: Puzzle, code: Code2,
  fingerprint: Fingerprint, workflow: Workflow,
}
const drivers = {
  'zerexa-v1': Orbit, 'noxc-v2': Waypoints, 'oauth2-userinfo-v1': Fingerprint,
  'powerdns-v1': ServerCog, 'cloudflare-v4': Sunrise, 'dnspod-v3': CloudCog,
  'nameservers-v1': Route, wasm: Braces,
}
export function PluginIcon({ symbol, driver, size = 20 }: { symbol?: string; driver?: string; size?: number }) {
  const key = typeof symbol === 'string' && Object.hasOwn(symbols, symbol) ? symbol as keyof typeof symbols : null
  const known = typeof driver === 'string' && Object.hasOwn(drivers, driver) ? driver as keyof typeof drivers : null
  const Icon = key ? symbols[key] : known ? drivers[known] : Puzzle
  return <Icon size={size} aria-hidden="true" focusable="false" data-plugin-icon={key || known || 'puzzle'} />
}
