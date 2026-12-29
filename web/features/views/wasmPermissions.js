// An enable switch is not a host permission grant. Keep the legacy compute-only
// mode distinct from tasks and from privileged packages, including in DNS pickers.
// API 3 adapters specify a wire protocol, not arbitrary network access. The
// FreeDNS host multiplexes four operations on the same exact endpoint; it
// cannot release a domain. Keep unknown protocols fail-closed at review.
function describeBackend(manifest, capabilities, flags) {
  const spec=manifest.backend, kind=capabilities?.[0], ep=spec?.endpoints
  if(!['backend.registrar','backend.oauth','backend.payment'].includes(kind)||!Array.isArray(capabilities)||capabilities.length!==1||!spec||!ep||Array.isArray(ep)||typeof ep!=='object'||
    !flags||typeof flags!=='object'||Array.isArray(flags)||Object.entries(flags).some(([k,v])=>!['storage','domain_read','secrets','authorization'].includes(k)||v!==false))return null
  if(Object.keys(spec).some(k=>!['endpoints','suffixes','protocol','callback_verification','field_aliases','order_schema'].includes(k)))return null
  if(spec.callback_verification!==undefined && (kind!=='backend.payment'||spec.callback_verification!=='guest'))return null
  const freeDNS=spec.protocol==='freedns-v1' && kind==='backend.registrar'
  if(spec.protocol!==undefined && !freeDNS)return null
  const ops=freeDNS?{api:'GET / POST'}:{
    'backend.registrar':{state:'GET',create:'POST',set_ns:'POST',release:'POST'},
    'backend.oauth':{authorize:'GET',token:'POST',userinfo:'GET'},
    'backend.payment':{create:'POST',verify:'POST'},
  }[kind]
  if(!ops||Object.keys(ops).length!==Object.keys(ep).length||Object.keys(ops).some(k=>{
    try{
      if(!Object.hasOwn(ep,k)||typeof ep[k]!=='string')return true
      const u=new URL(ep[k])
      return u.protocol!=='https:'||u.username||u.password||u.port||u.search||u.hash||u.origin+u.pathname!==ep[k]
    }catch{return true}
  }))return null
  return {backend:kind,freeDNS,operations:Object.entries(ops).map(([key,method])=>({key,method,url:ep[key]})),task:false,dns:false,network:[],writes:[],storage:false,domain:false,requested:true,host:true}
}

export function permissionsFor(manifest) {
  const capabilities = manifest?.capabilities
  const flags = manifest?.permissions === undefined ? {} : manifest.permissions
  if(manifest?.host_api==='3.0.0')return describeBackend(manifest,capabilities,flags)
  const legacy=['2.0.0','^2.0.0'].includes(manifest?.host_api)
  const secretAPI=['2.3.0','^2.3.0'].includes(manifest?.host_api)
  const writeAPI=secretAPI || ['2.2.0','^2.2.0'].includes(manifest?.host_api)
  if (!legacy && !writeAPI && !['2.1.0','^2.1.0'].includes(manifest?.host_api)) return null
  if (!Array.isArray(capabilities) || !capabilities.length || capabilities.length>2 || new Set(capabilities).size!==capabilities.length ||
      capabilities.some(c=>!['plugin.task','dns.nameservers'].includes(c)) ||
      !flags || typeof flags!=='object' || Array.isArray(flags) ||
      Object.keys(flags).some(k=>!['network','http_write','storage','domain_read','secrets','authorization'].includes(k)) ||
      ['storage','domain_read','secrets','authorization'].some(k=>flags[k]!==undefined && typeof flags[k]!=='boolean') ||
      (!secretAPI && (flags.secrets===true || flags.authorization!==undefined))) return null
  const network=flags.network === undefined ? [] : flags.network
  if (!Array.isArray(network) || network.length>8 || network.some(h=>typeof h!=='string' || h.length>253 || !h.includes('.') ||
       h.split('.').some(l=>!/^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$/.test(l)) ||
       /\.(localhost|localdomain|local|home|internal|intranet|lan|test|invalid|example|onion|arpa|svc|alt|corp|private|[0-9]+|0x[0-9a-f]+)$/.test(h)) ||
      new Set(network).size!==network.length) return null
  const writes=flags.http_write===undefined?[]:flags.http_write
  if(flags.http_write!==undefined && (!writeAPI || !capabilities.includes('plugin.task') ||
    !Array.isArray(writes) || !writes.length || writes.length>8 ||
    writes.some(rule=>{
      if(!rule || typeof rule!=='object' || Object.keys(rule).some(k=>!['url','methods'].includes(k)) ||
        typeof rule.url!=='string'||rule.url.length>1024||!Array.isArray(rule.methods)||!rule.methods.length||rule.methods.length>4||
        new Set(rule.methods).size!==rule.methods.length||rule.methods.some(m=>!['POST','PUT','PATCH','DELETE'].includes(m)))return true
      try{
        const u=new URL(rule.url)
        return u.protocol!=='https:'||u.origin+u.pathname!==rule.url||u.username||u.password||u.port||
          !u.hostname.includes('.')||!/^\/(?:[a-zA-Z0-9._~-]+(?:\/[a-zA-Z0-9._~-]+)*)?$/.test(u.pathname)
      }catch{return true}
    })||new Set(writes.map(r=>r.url)).size!==writes.length))return null
  const storage=flags.storage===true, domain=flags.domain_read===true
  if (legacy && (capabilities.length!==1 || capabilities[0]!=='dns.nameservers' || network.length || storage || domain)) return null
  const secrets=flags.secrets===true, authorization=flags.authorization===true
  if (authorization && !network.length && !writes.length) return null
  const host=!!(network.length || writes.length || storage || domain || secrets || authorization)
  return {task:capabilities.includes('plugin.task'),dns:capabilities.includes('dns.nameservers'), network,writes,storage,domain,
    secrets,authorization,host,requested:host || capabilities.includes('plugin.task')}
}
export function approvedFor(plugin,personal) {
  const p=permissionsFor(plugin?.manifest)
  return !!p && (!p.requested || (personal ? plugin.host_user_granted===true && plugin.host_consented===true : plugin.host_admin_granted===true))
}
export function dnsPickerEligible(plugin) {
  return plugin?.enabled && plugin.user_enabled && plugin.configured && permissionsFor(plugin.manifest)?.dns && approvedFor(plugin,true)
}
