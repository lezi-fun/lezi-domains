'use client'

import { useEffect, useRef, useState } from 'react'
import { ArrowUpRight, BookOpen, Check, Download, FileJson, KeyRound, LoaderCircle, Plus,
  ServerCog, Settings2, ShieldCheck, Trash2, Upload, X } from 'lucide-react'
import Link from '@/components/route-link'
import { repository } from '@/components/navigation'
import { useUi } from '@/components/providers'
import { confirmDialog } from '../confirm'
import { useToast } from '../hooks'
import axios from '../utils/axios'
import PageHeader from '../components/ui/PageHeader'
import YLoader from '../components/brand/YLoader'
import './plugins.css'

const path = '/api/admin/plugins'

function download(manifest) {
  const blob = new Blob([JSON.stringify(manifest, null, 2) + '\n'], { type: 'application/json' })
  const link = document.createElement('a')
  link.href = URL.createObjectURL(blob)
  link.download = manifest.id + '.json'
  link.click()
  setTimeout(() => URL.revokeObjectURL(link.href), 1000)
}

function Editor({ plugin, canEncrypt, busy, error, onClose, onSave }) {
  const { t } = useUi()
  const dialog = useRef(null)
  const [file, setFile] = useState(null)
  const [reset, setReset] = useState(false)
  const isZerexa = plugin?.manifest.driver === 'zerexa-v1'
  useEffect(() => {
    const el = dialog.current
    el.showModal()
    return () => el.close()
  }, [])
  function submit(event) {
    event.preventDefault()
    const data = new FormData(event.currentTarget)
    if (!plugin) return onSave(() => axios.post(path, data))
    const url = path + '/' + plugin.manifest.id + '/config'
    return onSave(() => reset ? axios.delete(url) : axios.put(url, Object.fromEntries(data)))
  }

  return <dialog ref={dialog} className="plugin-modal" aria-labelledby="plugin-title"
    onCancel={event => { event.preventDefault(); if (!busy) onClose() }}>
    <form onSubmit={submit}>
      <header>
        <h2 id="plugin-title">{plugin ? plugin.manifest.name : t('上传插件', 'Upload plugin')}</h2>
        <button type="button" className="icon-button" disabled={busy} aria-label={t('关闭', 'Close')} onClick={onClose}><X size={19} /></button>
      </header>
      {!plugin ? <>
        <p>{t('选择域名服务插件的 JSON 文件。安装后默认暂停，可以先检查配置再启用。', 'Select a domain plugin JSON file. New plugins start paused until you configure and enable them.')}</p>
        <label className="plugin-file">
          <FileJson size={29} />
          <strong>{file?.name || t('选择插件文件', 'Choose plugin file')}</strong>
          <span>JSON · {t('最大 16 KiB', 'Up to 16 KiB')}</span>
          <input type="file" name="file" accept=".json,application/json" required
            onChange={event => setFile(event.target.files[0] || null)} />
        </label>
        {file?.size > 16384 && <p role="alert">{t('文件超过 16 KiB', 'File exceeds 16 KiB')}</p>}
      </> : <>
        <p className="plugin-summary"><ServerCog size={16} />{plugin.manifest.driver} · {plugin.manifest.id}</p>
        {plugin.source === 'locked' && <p role="alert">{t('无法解密已保存的密钥，请核对服务器加密密钥或重新填写。', 'Cannot decrypt this key. Check the server secret or enter a replacement.')}</p>}
        {!canEncrypt && <p className="plugin-warning">{t('请先在服务器设置 PLUGIN_ENCRYPTION_KEY 并重启 API，才能保存密钥。', 'Set PLUGIN_ENCRYPTION_KEY on the server and restart the API to save keys.')}</p>}
        {reset ? <p>{t('这会删除后台保存的密钥与地址，并改用服务器环境变量。', 'This removes the saved credentials and restores server environment settings.')}</p> : <>
          <label>{t('接口地址', 'API origin')}
            <input type="url" name="base_url" defaultValue={plugin.base_url} required autoComplete="off"
              placeholder="https://api.example.org" disabled={!canEncrypt} />
          </label>
          {isZerexa && <label>{t('合作方 ID', 'Partner ID')}
            <input name="partner_id" required pattern="[a-zA-Z0-9_\-]{1,64}" autoComplete="off" disabled={!canEncrypt}
              defaultValue={plugin.partner_id || 'lezidomains'} />
          </label>}
          <label>{t('API 密钥', 'API key')}
            <input type="password" name="api_key" required={!plugin.configured} disabled={!canEncrypt}
              autoComplete="new-password" maxLength={4096}
              placeholder={plugin.configured ? t('留空保留原密钥', 'Leave blank to keep current key') : t('输入服务商提供的密钥', 'Enter your provider key')} />
          </label>
          <p className="plugin-note"><ShieldCheck size={16} />{t('密钥加密保存。更换地址或合作方 ID 时需重新填写。', 'Keys are encrypted. Changing the origin or partner ID requires a new key.')}</p>
        </>}
        {plugin.builtin && ['database', 'locked'].includes(plugin.source) &&
          <button type="button" className="text-button" onClick={() => setReset(!reset)}>
            {reset ? t('返回编辑', 'Back to settings') : t('恢复环境变量配置', 'Restore environment settings')}
          </button>}
      </>}
      {error && <p role="alert">{error}</p>}
      <footer>
        <button type="button" disabled={busy} className="button button-quiet" onClick={onClose}>{t('取消', 'Cancel')}</button>
        <button className="button button-primary" disabled={busy || (plugin ? !canEncrypt && !reset : !file || file.size > 16384)}>
          {busy ? <LoaderCircle className="animate-spin" size={16} /> : <Check size={16} />}
          {reset ? t('确认恢复', 'Restore') : plugin ? t('保存配置', 'Save settings') : t('安装插件', 'Install plugin')}
        </button>
      </footer>
    </form>
  </dialog>
}

export default function AdminPlugins() {
  const { t, language } = useUi()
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
  async function change(action) {
    if (busy) return
    setBusy(true)
    setError('')
    try {
      const result = await action()
      const id = result.data?.id
      setEditor(null)
      const list = await load()
      if (id && list) open(list.find(p => p.manifest.id === id))
      toast.success(id ? t('安装成功，请配置插件', 'Installed. Configure your plugin.') : t('已保存', 'Saved'))
    } catch (err) {
      const msg = err.response?.data?.error || t('操作失败，请重试', 'Could not save. Please retry.')
      if (editor) setError(msg)
      else toast.error(msg)
    } finally {
      setBusy(false)
    }
  }
  async function toggle(p) {
    if (p.enabled && !await confirmDialog(t('暂停后将隐藏关联后缀并停止新注册。已有域名和已付款订单会继续处理。', 'Pause new registrations and hide these suffixes? Existing domains and paid orders will still be serviced.'), { title: p.manifest.name })) return
    await change(() => axios.put(path + '/' + p.manifest.id + '/enabled', { enabled: !p.enabled }))
  }
  async function remove(p) {
    if (await confirmDialog(t('卸载会同时移除已保存的配置和密钥。', 'Uninstalling also deletes saved settings and credentials.'), { title: p.manifest.name })) {
      await change(() => axios.delete(path + '/' + p.manifest.id))
    }
  }
  const sources = {
    environment: t('环境变量', 'Environment'), database: t('后台配置', 'Saved settings'),
    none: t('未配置', 'Not configured'), locked: t('解密失败', 'Key unavailable'),
  }
  const list = [...(data?.plugins || [])].sort((a, b) => Number(b.builtin) - Number(a.builtin) || a.manifest.name.localeCompare(b.manifest.name))
  return <div className="y-page plugin-page">
    <PageHeader title={t('域名插件', 'Domain plugins')}
      description={t('管理上游注册服务、接入密钥和可用后缀。', 'Manage registration services, credentials and suffixes.')}
      actions={<>
        <a href={repository + '/blob/main/docs/plugins.md'} className="button button-quiet" target="_blank" rel="noreferrer"><BookOpen size={16} />{t('开发文档', 'Developer guide')}<ArrowUpRight size={14} /></a>
        <button className="button button-primary" disabled={busy || failed || !data} onClick={() => open('upload')}><Upload size={16} />{t('上传插件', 'Upload plugin')}</button>
      </>} />
    {failed ? <div role="alert" className="plugin-notice">{t('无法加载插件，请检查 API 版本和数据库迁移。', 'Could not load plugins. Check the API version and database migrations.')}
      <button className="text-button" onClick={() => load()}>{t('重试', 'Retry')}</button></div> : !data ? <YLoader /> :
      <div className="plugin-grid">{list.map(p => {
        const m = p.manifest
        const status = p.enabled ? t('已启用', 'Enabled') : p.configured ? t('已暂停', 'Paused') : t('待配置', 'Setup required')
        const unbound = m.suffixes.filter(s => !p.roots.includes(s))
        return <article className="y-panel plugin-card" key={m.id} data-driver={m.driver} aria-label={m.name}>
          <header>
            <span className="plugin-logo" aria-hidden>{m.name.slice(0, 1).toUpperCase()}</span>
            <div><h2>{m.name}</h2><span className="plugin-version">{p.builtin ? t('内置示例', 'Built-in example') : m.id} · v{m.version}</span></div>
            <button role="switch" aria-label={m.name + ' ' + t('接受新注册', 'new registrations')} aria-checked={p.enabled}
              disabled={busy || !p.configured} onClick={() => toggle(p)}><span>{status}</span><i /></button>
          </header>
          <p>{p.builtin && language === 'en-US' ? (m.driver === 'zerexa-v1' ? 'Registers by email, changes delegation and releases names.' : 'Checks points, handles review and falls back to the open API.') : m.description}</p>
          <div className="plugin-meta"><span><KeyRound size={15} />{sources[p.source]}</span><code>{m.driver}</code></div>
          <div className="plugin-roots">
            <strong>{p.roots.length ? t('已关联后缀', 'Linked suffixes') : t('可接入后缀', 'Supported suffixes')}</strong>
            <div>{(p.roots.length ? p.roots : m.suffixes).map(root => <code key={root}>.{root}</code>)}
              {p.enabled && unbound.length > 0 && <Link href={'/admin/root-domains?plugin=' + m.id}><Plus size={14} />{t('接入', 'Link')}</Link>}</div>
          </div>
          <footer>
            <button className={'button ' + (p.configured ? 'button-quiet' : 'button-primary')} disabled={busy} onClick={() => open(p)}><Settings2 size={16} />{t('配置插件', 'Configure')}</button>
            <button className="button" onClick={() => download(m)}><Download size={16} />{p.builtin ? t('下载示例', 'Example') : t('下载清单', 'Manifest')}</button>
            {!p.builtin && !p.enabled && !p.roots.length &&
              <button aria-label={t('卸载', 'Uninstall') + ' ' + m.name} disabled={busy} className="icon-button" onClick={() => remove(p)}><Trash2 size={17} /></button>}
          </footer>
        </article>
      })}</div>}
    {editor && <Editor plugin={editor === 'upload' ? null : editor} canEncrypt={data.can_encrypt} busy={busy} error={error} onClose={() => open(null)} onSave={change} />}
  </div>
}
