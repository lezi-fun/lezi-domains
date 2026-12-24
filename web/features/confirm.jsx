'use client'

import { useEffect, useState } from 'react'
import { TriangleAlert } from 'lucide-react'

// 站内统一确认弹窗，替代浏览器原生 confirm/alert。
// 用法：if (!await confirmDialog(message)) return
let pendingResolve = null
let pendingRequest = null
const listeners = new Set()

export function confirmDialog(message, options = {}) {
  return new Promise(resolve => {
    if (pendingResolve) pendingResolve(false)
    pendingResolve = resolve
    pendingRequest = { message: String(message), ...options }
    listeners.forEach(fn => fn(pendingRequest))
  })
}

function settle(result) {
  const resolve = pendingResolve
  pendingResolve = null
  pendingRequest = null
  listeners.forEach(fn => fn(null))
  if (resolve) resolve(result)
}

export function ConfirmHost() {
  const [request, setRequest] = useState(pendingRequest)
  useEffect(() => {
    const fn = next => setRequest(next)
    listeners.add(fn)
    setRequest(pendingRequest)
    return () => listeners.delete(fn)
  }, [])
  useEffect(() => {
    if (!request) return
    const onKey = event => { if (event.key === 'Escape') settle(false) }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [request])
  if (!request) return null
  const zh = (document.documentElement.lang || 'zh-CN').startsWith('zh')
  return <div className="dnssec-dialog-scrim" onClick={() => settle(false)}>
    <div className="dnssec-dialog" role="alertdialog" aria-modal="true" aria-labelledby="confirm-dialog-title"
      onClick={event => event.stopPropagation()}>
      <div className="dnssec-dialog-icon"><TriangleAlert size={26} aria-hidden /></div>
      <h3 id="confirm-dialog-title">{request.title || (zh ? '请确认' : 'Please confirm')}</h3>
      <p style={{ whiteSpace: 'pre-line' }}>{request.message}</p>
      <div className="dnssec-dialog-actions">
        <button type="button" className="button button-quiet" onClick={() => settle(false)}>
          {request.cancelText || (zh ? '取消' : 'Cancel')}
        </button>
        <button type="button" className="button button-danger" autoFocus onClick={() => settle(true)}>
          {request.confirmText || (zh ? '确认' : 'Confirm')}
        </button>
      </div>
    </div>
  </div>
}
