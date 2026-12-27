// An enable switch is not a host permission grant. Keep the legacy compute-only
// mode distinct from tasks and from privileged packages, including in DNS pickers.
export function permissionsFor(manifest) {
  const capabilities = manifest?.capabilities
  const flags = manifest?.permissions === undefined ? {} : manifest.permissions
  const legacy=['2.0.0','^2.0.0'].includes(manifest?.host_api)
  if (!legacy && !['2.1.0','^2.1.0'].includes(manifest?.host_api)) return null
  if (!Array.isArray(capabilities) || !capabilities.length || capabilities.length>2 || new Set(capabilities).size!==capabilities.length ||
      capabilities.some(c=>!['plugin.task','dns.nameservers'].includes(c)) ||
      !flags || typeof flags!=='object' || Array.isArray(flags) ||
      Object.keys(flags).some(k=>!['network','storage','domain_read','secrets'].includes(k)) ||
      ['storage','domain_read','secrets'].some(k=>flags[k]!==undefined && typeof flags[k]!=='boolean') ||
      flags.secrets===true) return null
  const network=flags.network === undefined ? [] : flags.network
  if (!Array.isArray(network) || network.length>8 || network.some(h=>typeof h!=='string' || h.length>253 || !h.includes('.') ||
       h.split('.').some(l=>!/^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$/.test(l)) ||
       /\.(localhost|localdomain|local|home|internal|intranet|lan|test|invalid|example|onion|arpa|svc|alt|corp|private|[0-9]+|0x[0-9a-f]+)$/.test(h)) ||
      new Set(network).size!==network.length) return null
  const storage=flags.storage===true, domain=flags.domain_read===true
  if (legacy && (capabilities.length!==1 || capabilities[0]!=='dns.nameservers' || network.length || storage || domain)) return null
  return {task:capabilities.includes('plugin.task'),dns:capabilities.includes('dns.nameservers'), network,storage,domain,
    requested:!!(network.length || storage || domain || capabilities.includes('plugin.task')), host:!!(network.length || storage || domain)}
}
export function approvedFor(plugin,personal) {
  const p=permissionsFor(plugin?.manifest)
  return !!p && (!p.requested || (personal ? plugin.host_user_granted===true && plugin.host_consented===true : plugin.host_admin_granted===true))
}
export function dnsPickerEligible(plugin) {
  return plugin?.enabled && plugin.user_enabled && plugin.configured && permissionsFor(plugin.manifest)?.dns && approvedFor(plugin,true)
}
