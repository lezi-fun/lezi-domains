// Checkout mirrors the registration contract for early, helpful validation.
// The Go registrar remains authoritative and independently validates every write.
export function parseIPv4(value) {
  if (typeof value !== 'string') return null
  const parts=value.split('.')
  if(parts.length!==4||parts.some(p=>! /^(?:0|[1-9]\d{0,2})$/.test(p)||Number(p)>255))return null
  return parts.map(Number)
}
export function parseIPv6(value) {
  if(typeof value!=='string'||!/^[\da-f:.]+$/i.test(value)||!value.includes(':'))return null
  let ip=value
  if(ip.includes('.')){
    const i=ip.lastIndexOf(':'),v4=parseIPv4(ip.slice(i+1))
    if(!v4)return null
    ip=ip.slice(0,i+1)+((v4[0]<<8)|v4[1]).toString(16)+':'+((v4[2]<<8)|v4[3]).toString(16)
  }
  const halves=ip.split('::')
  if(halves.length>2)return null
  const split=s=>s?s.split(':'):[]
  const left=split(halves[0]),right=halves.length===2?split(halves[1]):[]
  if([...left,...right].some(p=>!/^[\da-f]{1,4}$/i.test(p)))return null
  const count=left.length+right.length
  if(halves.length===1?count!==8:count>=8)return null
  const words=[...left,...Array(8-count).fill('0'),...right].map(v=>parseInt(v,16))
  // Match netip.Is4In6(), IPv4-mapped addresses are not IPv6 for this contract.
  if(words.slice(0,5).every(n=>n===0)&&words[5]===0xffff)return null
  return words
}
export function isPublicAddress(value,family){
  if(family===4){
    const ip=parseIPv4(value)
    if(!ip)return false
    const [a,b,c]=ip
    return !(a===0||a===10||a===127||a>=224||a===100&&b>=64&&b<=127||a===169&&b===254||a===172&&b>=16&&b<=31||a===192&&(
      b===168||b===0&&(c===0||c===2)
    )||a===198&&(b===18||b===19||b===51&&c===100)||a===203&&b===0&&c===113)
  }
  const ip=parseIPv6(value)
  return !!ip && !(
    ip.slice(0,6).every(n=>n===0) || (ip[0]&0xfe00)===0xfc00 ||
    (ip[0]&0xffc0)===0xfe80 || (ip[0]&0xffc0)===0xfec0 ||
    (ip[0]&0xff00)===0xff00 || ip[0]===0x2001&&ip[1]===0x0db8
  )
}
export function validSchemaFormat(value, format){
  if(format==='ipv4')return !!parseIPv4(value)
  if(format==='ipv6')return !!parseIPv6(value)
  if(format==='hostname'){
    if(typeof value!=='string'||/[^\x00-\x7f]/.test(value))return false
    const host=value.toLowerCase().replace(/\.$/,'')
    return host.length>=3&&host.length<=253&&host.includes('.')&&!host.endsWith('.localhost')&&!parseIPv4(host)&&host.split('.').every(label=>/^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$/.test(label))
  }
  return true
}
export function recordProblems(values,keys){
  const errors=Object.create(null)
  const addressKeys=keys.filter(k=>k==='apex_ipv4'||k==='apex_ipv6')
  let validAddress=false
  for(const k of addressKeys){
    const v=values[k]
    if(v===undefined||v==='')continue
    if(typeof v!=='string'||!isPublicAddress(v,k==='apex_ipv4'?4:6))errors[k]=k==='apex_ipv4'?'ipv4_public':'ipv6_public'
    else validAddress=true
  }
  const txt=values.apex_txt
  if(txt!==undefined&&txt!==''&&(typeof txt!=='string'||txt.trim()!==txt||/\p{Cc}/u.test(txt)||new TextEncoder().encode(txt).length>255))errors.apex_txt='txt_invalid'
  return {errors,validAddress,addressKeys}
}
