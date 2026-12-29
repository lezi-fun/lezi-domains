// A successful HTTP transfer is not an installation receipt. Bind the
// readback to the exact archive, never just the filename, ID, or version.
import {permissionsFor} from './wasmPermissions'
export const isDigest=v=>typeof v==='string'&&/^[a-f0-9]{64}$/.test(v)
const isID=v=>typeof v==='string'&&/^[a-z][a-z0-9-]{0,19}$/.test(v)
export function reviewedImport(data) {
  if(data?.code!=='plugin_import_review')return null
  const r=data.review
  if(!isDigest(r?.digest)||!isID(r.manifest?.id)||typeof r.manifest.name!=='string'||
    typeof r.personal!=='boolean'||!permissionsFor(r.manifest)?.host||
    ![r.admin_fields,r.user_fields].every(xs=>Array.isArray(xs)&&xs.every(x=>typeof x==='string')))return null
  return r
}
export async function archiveDigest(file) {
  // Raw modules are deterministically packed with their sidecars on the
  // server; a hash of the .wasm alone is NOT the installed package digest.
  if(!file?.name?.toLowerCase().endsWith('.ldplugin')||!globalThis.crypto?.subtle)return null
  try{return Array.from(new Uint8Array(await crypto.subtle.digest('SHA-256',await file.arrayBuffer())),b=>b.toString(16).padStart(2,'0')).join('')}
  catch{return null}
}
export function importReceipt(response,known) {
  const r=response?.data
  if(response?.status!==201||!isID(r?.id)||!isDigest(r.digest)||
    (known?.id&&r.id!==known.id)||(known?.digest&&r.digest!==known.digest))return null
  return {id:r.id,digest:r.digest}
}
export function matchInstalled(list,expected) {
  if(!Array.isArray(list)||!isDigest(expected?.digest))return null
  return list.find(p=>isID(p?.manifest?.id)&&p.digest===expected.digest&&(!expected.id||expected.id===p.manifest.id))||null
}
export function importFailure(err,t){
  const code=err.response?.data?.code, status=err.response?.status
  if(status===428)return t('服务端要求先审核权限，但此页面无法识别审核内容。本次请求没有安装插件；请核对前后端版本。','The server requires a permission review this page cannot display. This request did not install the plugin. Check the frontend and API versions.')
  if(status===409&&code==='plugin_review_changed')return t('插件与已审核文件不一致，未安装。请重新选择文件并审核。','The file differs from the reviewed package. Nothing was installed. Select the file and review it again.')
  if(status===409&&code==='plugin_registry_full')return t('插件仓库容量已满，无法添加该文件。','The plugin registry is full; this file could not be added.')
  if(status===409)return t('插件 ID 已占用或安装状态冲突。未覆盖已有插件，请核对插件列表与版本。','The plugin ID is already in use or its state conflicts. Existing plugins were not overwritten. Check the list and version.')
  if(code==='plugin_backend_metadata')return t('注册商或登录插件名称或描述不符合宿主限制（名称最多 48 字，描述最多 200 字）。未安装。','The provider name or description is invalid (48 and 200 characters maximum). It was not installed.')
  if(code==='plugin_package_invalid')return t('插件包未通过校验。请核对清单中的 host_api、协议、必需文件和配置结构；没有安装。','Package validation failed. Check the manifest host_api, protocol, required files and configuration schemas. Nothing was installed.')
  return null
}
