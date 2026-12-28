// Manifest icons are tokens. Only the server's bounded, re-encoded PNGs and
// this fixed local artwork may be used as images; never remote URLs or SVG input.
import { Github, Braces, Cloud, CloudCog, Code2, Fingerprint, Globe2, KeyRound, Layers,
  Network, Orbit, Puzzle, Route, ServerCog, ShieldCheck, Sunrise, Waypoints, Workflow } from 'lucide-react'

const symbols = {
  globe: Globe2, network: Network, server: ServerCog, cloud: Cloud, shield: ShieldCheck,
  key: KeyRound, layers: Layers, orbit: Orbit, puzzle: Puzzle, code: Code2,
  fingerprint: Fingerprint, workflow: Workflow, github: Github, cloudflare: Sunrise, dnspod: CloudCog,
}
const drivers = {
  'zerexa-v1': Orbit, 'noxc-v2': Waypoints, 'oauth2-userinfo-v1': Fingerprint,
  'powerdns-v1': ServerCog, 'cloudflare-v4': Sunrise, 'dnspod-v3': CloudCog,
  'nameservers-v1': Route, wasm: Braces,
}
export function PluginIcon({ symbol, driver, size = 20 }: { symbol?: string; driver?: string; size?: number }) {
  const png=typeof symbol==='string' && symbol.length<=24*1024 && /^data:image\/png;base64,iVBORw0KGgo[A-Za-z0-9+/]+={0,2}$/.test(symbol)
  if (png || symbol==='nodeloc') return <img alt="" aria-hidden="true" data-plugin-icon={png?'custom-png':'nodeloc'}
    src={png?symbol:'/brand/nodeloc.svg'} width={size} height={size} style={{objectFit:'contain',width:size,height:size,flexShrink:0}}/>
  const key = typeof symbol === 'string' && Object.hasOwn(symbols, symbol) ? symbol as keyof typeof symbols : null
  const known = typeof driver === 'string' && Object.hasOwn(drivers, driver) ? driver as keyof typeof drivers : null
  const Icon = key ? symbols[key] : known ? drivers[known] : Puzzle
  return <Icon size={size} aria-hidden="true" focusable="false" data-plugin-icon={key || known || 'puzzle'} />
}
