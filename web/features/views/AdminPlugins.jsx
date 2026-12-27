'use client'

import { useEffect, useRef, useState } from 'react'
import { ArrowUpRight, BookOpen, Check, Download, FileJson, KeyRound, LoaderCircle, Plus,
  ServerCog, ShieldCheck, Settings2, Trash2, Upload, X, Globe2, Puzzle, UserRound } from 'lucide-react'
import Link from '@/components/route-link'
import { PluginIcon } from '@/components/plugin-icon'
import { repository } from '@/components/navigation'
import { useUi } from '@/components/providers'
import { confirmDialog } from '../confirm'
import { useToast } from '../hooks'
import axios from '../utils/axios'
import PageHeader from '../components/ui/PageHeader'
import YLoader from '../components/brand/YLoader'
import PluginConnection from './PluginConnection'
import PluginFields from './PluginFields'
import WasmPlugins, {packageMax, useWasmPlugins, wasmFailure} from './WasmPlugins'
import './plugins.css'


function download(manifest) {
  const blob = new Blob([JSON.stringify(manifest, null, 2) + '\n'], { type: 'application/json' })
  const link = document.createElement('a')
  link.href = URL.createObjectURL(blob)
  link.download = manifest.id + '.json'
  link.click()
  setTimeout(() => URL.revokeObjectURL(link.href), 1000)
}

function Editor({ personal, path, wasmPath, wasmAvailable, callback, plugin, canEncrypt, busy, error, onClose, onSave }) {
  const { t } = useUi()
  const dialog = useRef(null)
  const [file, setFile] = useState(null)
  const [reset, setReset] = useState(false)
  const isWasm = file?.name.toLowerCase().endsWith('.ldplugin')
  const invalidFile = !file || file.size < 1 || (!isWasm && !file.name.toLowerCase().endsWith('.json')) ||
    file.size > (isWasm ? packageMax : 16384) || (isWasm && !wasmAvailable)
  const needsKey = plugin && plugin.kind !== 'nameservers'
  useEffect(() => {
    const el = dialog.current
    el.showModal()
    return () => el.close()
  }, [])
  function submit(event) {
    event.preventDefault()
    const data = new FormData(event.currentTarget)
    if (!plugin) {
      if (invalidFile) return
      return onSave(() => axios.post(isWasm ? wasmPath : path, data), isWasm)
    }
    const url = path + '/' + plugin.manifest.id + '/config'
    const settings = Object.fromEntries(data)
    if (typeof settings.nameservers === 'string') {
      settings.nameservers = settings.nameservers.split(/\s+/).filter(Boolean)
    }
    return onSave(() => reset ? axios.delete(url) : axios.put(url, settings))
  }

  return <dialog ref={dialog} className="plugin-modal" aria-labelledby="plugin-title"
    onCancel={event => { event.preventDefault(); if (!busy) onClose() }}>
    <form onSubmit={submit}>
      <header>
        <h2 id="plugin-title">{plugin ? plugin.manifest.name : t('上传插件', 'Upload plugin')}</h2>
        <button type="button" className="icon-button" disabled={busy} aria-label={t('关闭', 'Close')} onClick={onClose}><X size={19} /></button>
      </header>
      {!plugin ? <>
        <p>{t('上传 .json 可接入内置驱动；上传 .ldplugin 可安装独立的 WASM 模块。两者都默认暂停。', 'Upload a .json for a built-in driver, or a .ldplugin for an independent WASM module. Both start paused.')}</p>
        <label className="plugin-file">
          <FileJson size={29} />
          <strong>{file?.name || t('选择插件文件', 'Choose plugin file')}</strong>
          <span>JSON ≤ 16 KiB · .ldplugin ≤ 4 MiB</span>
          <input type="file" name="file" accept=".json,.ldplugin" required
            onChange={event => setFile(event.target.files[0] || null)} />
        </label>
        {isWasm && <p className="plugin-note"><ShieldCheck size={16}/>{t('安装不会自动运行或授权模块，请先核对开发者提供的摘要。','Installation does not run or authorize the module. Compare its digest with the developer’s release.')}</p>}
        {file && invalidFile && <p role="alert">{isWasm && !wasmAvailable ? t('沙箱服务不可用，请先更新 API。','Sandbox service unavailable. Update the API first.') : t('请选择格式和大小均符合要求的非空文件。','Choose a non-empty file of the indicated type and size.')}</p>}
      </> : <>
        <p className="plugin-summary"><ServerCog size={16} />{plugin.manifest.driver} · {plugin.manifest.id}</p>
        {plugin.source === 'locked' && <p role="alert">{t('无法解密已保存的密钥，请核对服务器加密密钥或重新填写。', 'Cannot decrypt this key. Check the server secret or enter a replacement.')}</p>}
        {needsKey && !canEncrypt && <p className="plugin-warning">{t('请先在服务器设置 PLUGIN_ENCRYPTION_KEY 并重启 API，才能保存密钥。', 'Set PLUGIN_ENCRYPTION_KEY on the server and restart the API to save keys.')}</p>}
        {reset ? <p>{t('这会删除后台保存的密钥与地址，并改用服务器环境变量。', 'This removes the saved credentials and restores server environment settings.')}</p> : <PluginFields plugin={plugin} callback={callback} personal={personal} />}
        {plugin.builtin && ['database', 'locked'].includes(plugin.source) &&
          <button type="button" className="text-button" onClick={() => setReset(!reset)}>
            {reset ? t('返回编辑', 'Back to settings') : t('恢复环境变量配置', 'Restore environment settings')}
          </button>}
      </>}
      {error && <p role="alert">{error}</p>}
      <footer>
        <button type="button" disabled={busy} className="button button-quiet" onClick={onClose}>{t('取消', 'Cancel')}</button>
        <button className="button button-primary" disabled={busy || (plugin ? needsKey && !canEncrypt && !reset : invalidFile)}>
          {busy ? <LoaderCircle className="animate-spin" size={16} /> : <Check size={16} />}
          {reset ? t('确认恢复', 'Restore') : plugin ? t('保存配置', 'Save settings') : t('安装插件', 'Install plugin')}
        </button>
      </footer>
    </form>
  </dialog>
}

export default function PluginCenter({ personal = false }) {
  const path = personal ? '/api/user/plugins' : '/api/admin/plugins'
  const [filter, setFilter] = useState('all')
  const { t, language, session } = useUi()
  const wasmPath = personal ? '/api/user/wasm-plugins' : '/api/admin/wasm-plugins'
  const wasm = useWasmPlugins(wasmPath, session?.user?.id)
  const toast = useToast()
  const [data, setData] = useState(null)
  const [failed, setFailed] = useState(false)
  const [busy, setBusy] = useState(false)
  const [editor, setEditor] = useState(null)
  const [error, setError] = useState('')

  async function load(signal) {
    setFailed(false)
    try {
      const { data } = await axios.get(path, { signal })
      setData(data)
      setFilter(current => data.plugins?.some(p => (p.kind || 'registrar') === current) ? current : 'all')
      return data.plugins
    } catch {
      if (!signal?.aborted) setFailed(true)
    }
  }
  useEffect(() => {
    const controller = new AbortController()
    void load(controller.signal)
    return () => controller.abort()
  }, [])
  function open(value) {
    setError('')
    setEditor(value)
  }
  async function change(action, wasmInstall = false) {
    if (busy) return
    setBusy(true)
    setError('')
    try {
      const result = await action()
      const id = result.data?.id
      setEditor(null)
      if (wasmInstall) {
        setFilter('all')
        const fresh = await wasm.load()
        const installed = fresh?.plugins.find(p => p.manifest.id === id && p.digest === result.data?.digest)
        if (installed) toast.success(t('沙箱插件已安装，默认暂停。','Sandbox plugin installed and paused.'))
        else toast.error(t('安装已提交，但尚未核对到对应模块。请刷新列表。','Installation submitted, but the module was not verified. Refresh the list.'))
        return
      }
      const list = await load()
      if (id && list) {
        setFilter('all')
        open(list.find(p => p.manifest.id === id))
      }
      toast.success(id ? t('安装成功，请配置插件', 'Installed. Configure your plugin.') : t('已保存', 'Saved'))
    } catch (err) {
      const msg = wasmInstall ? wasmFailure(err,t,true) : err.response?.data?.error || t('操作失败，请重试', 'Could not save. Please retry.')
      if (editor) setError(msg)
      else toast.error(msg)
    } finally {
      setBusy(false)
    }
  }
  const kinds = {
    all: t('全部', 'All'), registrar: t('域名注册', 'Registration'), oauth: t('第三方登录', 'Sign-in'),
    dns: t('权威 DNS', 'Authoritative DNS'), delegation: t('云解析', 'Cloud DNS'), nameservers: t('NS 预设', 'NS presets'),
  }
  const sources = {
    environment: t('环境变量', 'Environment'), database: t('后台配置', 'Saved settings'), personal: t('个人配置', 'Personal'),
    none: t('未配置', 'Not configured'), locked: t('密钥不可用', 'Key unavailable'),
  }
  async function toggle(p, users = false) {
    const enabled = users ? p.user_enabled : p.enabled
    const impact = users ? t('用户将不能再读取或使用此连接，已应用的 NS 保持不变。', 'Users will lose access to this connection. Existing NS records stay in place.')
      : p.kind === 'oauth' ? t('暂停后用户无法通过此入口登录，请确认已有其他登录方式。', 'Check that users have another sign-in method before pausing.')
      : p.kind === 'registrar' ? t('暂停后隐藏关联后缀，已有域名和已付款订单继续处理。', 'Hide these suffixes? Existing domains and paid orders will still be serviced.')
      : t('暂停后不可新增绑定，已接入的域名继续使用当前设置。', 'Pause new connections? Existing domains keep their settings.')
    if (enabled && !await confirmDialog(impact, { title: p.manifest.name })) return
    await change(() => axios.put(path + '/' + p.manifest.id + (users ? '/users' : '/enabled'), { enabled: !enabled }))
  }
  async function remove(p) {
    const message = personal ? t('移除个人配置和已保存的密钥，不改变当前委派。', 'Remove your saved settings and key? Current delegations will not change.')
      : t('卸载会删除此插件的站点配置及所有用户保存的个人配置和密钥。', 'Uninstall this plugin and erase all site and user credentials for it?')
    if (await confirmDialog(message, { title: p.manifest.name })) {
      await change(() => axios.delete(path + '/' + p.manifest.id + (personal ? '/config' : '')))
    }
  }
  const list = [...(data?.plugins || [])].sort((a, b) => Number(b.builtin) - Number(a.builtin) || a.manifest.name.localeCompare(b.manifest.name))
  const visible = list.filter(p => filter === 'all' || (p.kind || 'registrar') === filter)
  return <div className="y-page plugin-page">
    <PageHeader title={personal ? t('我的插件', 'My plugins') : t('插件中心', 'Plugins')}
      description={personal ? t('连接 DNS 账号，保存常用的域名服务器。', 'Connect a DNS account or save a nameserver preset.')
        : t('管理登录、域名注册和 DNS 服务。站点接入与个人使用可分别开启。', 'Manage sign-in, registration and DNS. Control personal connections separately.')}
      actions={personal ? <Link className="button button-quiet" href="/domains"><Globe2 size={16} />{t('域名管理', 'Domains')}</Link> : <>
        <a href={repository + '/blob/main/docs/plugins.md'} className="button button-quiet" target="_blank" rel="noreferrer"><BookOpen size={16} />{t('开发文档', 'Developer guide')}<ArrowUpRight size={14} /></a>
        <button className="button button-primary" disabled={busy || failed || !data} onClick={() => open('upload')}><Upload size={16} />{t('上传插件', 'Upload plugin')}</button>
      </>} />
    {failed ? <div role="alert" className="plugin-notice">{t('无法加载插件，请检查服务和数据库迁移。', 'Could not load plugins. Check API and migrations.')}
      <button className="text-button" onClick={() => load()}>{t('重试', 'Retry')}</button></div> : !data ? <YLoader /> : <>
      {list.length > 0 && <div className="plugin-filters" role="group" aria-label={t('插件分类', 'Categories')}>
        {Object.entries(kinds).map(([kind, name]) => {
          const count = kind === 'all' ? list.length : list.filter(p => (p.kind || 'registrar') === kind).length
          return count > 0 && <button key={kind} aria-pressed={filter === kind} onClick={() => setFilter(kind)}>{name}<small>{count}</small></button>
        })}
      </div>}
      {!visible.length && <div className="y-panel plugin-empty"><Puzzle size={30} />
        <h2>{personal ? t('暂无个人内置驱动', 'No personal built-in drivers available') : t('尚未安装内置驱动清单', 'No built-in driver manifests installed')}</h2>
        <p>{personal ? t('管理员开放插件后，就能在这里配置自己的账号。', 'Plugins appear here once the administrator opens them for personal use.') : t('下载下方示例即可开始。', 'Start with a template below.')}</p>
      </div>}
      <div className="plugin-grid">{visible.map(p => {
        const m = p.manifest
        const kind = p.kind || 'registrar'
        const roots = p.roots || []
        const suffixes = m.suffixes || []
        const canBind = p.enabled && (kind === 'dns' || kind === 'delegation' || suffixes.some(s => !roots.includes(s)))
        const canRemove = personal ? p.source !== 'none' : !p.builtin && !p.enabled && !p.user_enabled && !roots.length
        const status = p.enabled ? t('已启用', 'Enabled') : p.configured ? t('已暂停', 'Paused') : t('待配置', 'Setup required')
        return <article className="y-panel plugin-card" key={m.id} data-kind={kind} data-driver={m.driver} aria-label={m.name}>
          <header>
            <span className="plugin-logo" aria-hidden><PluginIcon symbol={m.icon} driver={m.driver} size={23} /></span>
            <div><h2>{m.name}</h2><span className="plugin-version">{kinds[kind]} · v{m.version}</span></div>
            {!personal && <button role="switch" aria-label={m.name + ' ' + t('站点接入', 'site access')} aria-checked={p.enabled}
              disabled={busy || !p.configured} onClick={() => toggle(p)}><span>{status}</span><i /></button>}
          </header>
          <p>{p.builtin && language === 'en-US' ? (m.driver === 'zerexa-v1' ? 'Registers by email, changes delegation and releases names.' : 'Checks points, handles review and falls back to the open API.') : m.description}</p>
          <div className="plugin-meta"><span><KeyRound size={15} />{sources[p.source]}</span><code>{m.driver}</code></div>
          {personal && !p.user_enabled && <p>{t('管理员已暂停个人接入，你仍可删除自己的配置。', 'Personal use is paused. You can still delete your settings.')}</p>}
          {!personal && ['delegation', 'nameservers'].includes(kind) &&
            <button type="button" className="plugin-personal" aria-pressed={p.user_enabled} disabled={busy} onClick={() => toggle(p, true)}>
              <UserRound size={16} />{t('允许用户自行配置', 'Allow personal connections')}<strong>{p.user_enabled ? t('已开放', 'On') : t('未开放', 'Off')}</strong>
            </button>}
          {!personal && (canBind || roots.length > 0 || suffixes.length > 0) && <div className="plugin-roots">
            <strong>{roots.length ? t('已关联后缀', 'Linked suffixes') : t('接入根域名', 'Connect a root')}</strong>
            <div>{(roots.length ? roots : suffixes).map(root => <code key={root}>.{root}</code>)}
              {canBind && <Link href={'/admin/root-domains?plugin=' + m.id}><Plus size={14} />{t('接入', 'Link')}</Link>}</div>
          </div>}
          {p.nameservers?.length > 0 && <div className="plugin-roots"><div>{p.nameservers.map(host => <code key={host}>{host}</code>)}</div></div>}
          <footer>
            {(!personal || p.user_enabled) && <button className={'button ' + (p.configured ? 'button-quiet' : 'button-primary')} disabled={busy} onClick={() => open(p)}><Settings2 size={16} />{t('配置插件', 'Configure')}</button>}
            {personal && p.enabled && <PluginConnection plugin={p} />}
            {!personal && <button className="button" onClick={() => download(m)}><Download size={16} />{p.builtin ? t('下载示例', 'Example') : t('下载清单', 'Manifest')}</button>}
            {canRemove && <button aria-label={(personal ? t('删除配置', 'Remove settings') : t('卸载', 'Uninstall')) + ' ' + m.name}
              disabled={busy} className="icon-button" onClick={() => remove(p)}><Trash2 size={17} /></button>}
          </footer>
        </article>
      })}</div>
      {filter === 'all' && <WasmPlugins key={String(session?.user?.id || '') + ':' + personal} personal={personal} path={wasmPath} model={wasm}/>}
      {!personal && data.examples?.length > 0 && <section className="plugin-examples">
        <h2>{t('插件示例', 'Plugin examples')}</h2>
        <p>{t('下载清单，按需修改 ID 和名称后上传。密钥在安装后单独填写。', 'Download a manifest, edit its ID or name and upload it. Enter credentials after installation.')}</p>
        <div>{data.examples.map(m => {
          return <button className="y-tile" key={m.id} onClick={() => download(m)}><PluginIcon symbol={m.icon} driver={m.driver} size={19} />
            <span>{m.name}<small>{m.driver}</small></span><Download size={15} /></button>
        })}</div>
      </section>}
    </>}
    {editor && <Editor path={path} wasmPath={wasmPath} wasmAvailable={!!wasm.data} personal={personal} callback={data.callback_base} plugin={editor === 'upload' ? null : editor}
      canEncrypt={data.can_encrypt} busy={busy} error={error} onClose={() => open(null)} onSave={change} />}
  </div>
}
