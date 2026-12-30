'use client'

import Image from 'next/image'
import { useRouter } from 'next/navigation'
import { useEffect, useRef, useState } from 'react'
import {
  AppWindow, ArrowRight, CircleAlert, CircleUserRound, Fingerprint, Gauge, Globe2, ShieldCheck,
  KeyRound, Link2, LoaderCircle, LockKeyhole, Mail, RotateCw, X,
} from 'lucide-react'
import { api, ApiError } from '@/lib/api'
import { useJson } from '@/lib/client'
import mark from '../public/brand/lezidomain-mark.png'
import { useUi } from './providers'
import './oauth-consent.css'

export interface OAuthAuthorizeParams {
  response_type?: string
  client_id?: string
  redirect_uri?: string
  scope?: string
  state?: string
  code_challenge?: string
  code_challenge_method?: string
}

export const OAuthAppIcons = { app: AppWindow, mail: Mail, key: KeyRound, shield: ShieldCheck, globe: Globe2 }
interface RequestInfo { client_id: string; name: string; scope: string; icon: keyof typeof OAuthAppIcons; legacy: boolean; redirect_uri: string; revision: number }
type Decision = 'approve' | 'deny'
type Failure = 'request' | 'disabled' | 'session' | 'unknown' | 'changed'

// For display only. The address is never a link; only the Go provider may
// decide whether a callback is allowed and return a navigation target.
function destinationHost(uri: string | undefined) {
  try {
    const url = new URL(uri || '')
    return ['https:', 'http:'].includes(url.protocol) ? url.host : ''
  } catch { return '' }
}

function failureKind(error: unknown): Failure {
  if (!(error instanceof ApiError)) return 'unknown'
  if (error.status === 401) return 'session'
  if (error.data.error === 'oauth_not_configured') return 'disabled'
  if (error.status === 409) return 'changed'
  if (error.status === 400) return 'request'
  return 'unknown'
}

// Consent is always a deliberate authenticated POST, including denial.
// No URL field alone proves a caller's identity or authorizes a redirect.
export function OAuthAuthorize({ params }: { params: OAuthAuthorizeParams }) {
  const { t, session, siteName } = useUi()
  const router = useRouter()
  const flight = useRef<AbortController | null>(null)
  const [pending, setPending] = useState<Decision | null>(null)
  const [failure, setFailure] = useState<Failure | null>(null)
  const query = new URLSearchParams(
    Object.entries(params).filter((entry): entry is [string, string] => typeof entry[1] === 'string' && entry[1] !== ''),
  ).toString()
  const incomplete = params.response_type !== 'code' || !params.client_id || !params.redirect_uri
  const request = useJson<RequestInfo>(incomplete ? null : '/oauth/request?' + query)
  const info = request.data
  const invalid = incomplete || !!request.error
  const client = info?.legacy ? t('乐子 Mail', 'LeziMail') : info?.name || ''
  const ClientIcon = OAuthAppIcons[info?.icon || 'app'] || AppWindow
  const host = destinationHost(info?.redirect_uri)
  const state = invalid ? 'invalid' : !session || !info ? 'checking' : !session.signedIn ? 'login' : !session.user ? 'unknown-account' : 'ready'
  const busy = pending !== null
  const scopes = (info?.scope || '').split(/\s+/)
  const sharesEmail = scopes.includes('email')
  const sharesProfile = info?.legacy || scopes.includes('profile')

  useEffect(() => {
    if (state === 'login') router.replace('/login?next=' + encodeURIComponent('/oauth/authorize?' + query))
  }, [state, query, router])
  useEffect(() => () => flight.current?.abort(), [])

  async function decide(decision: Decision) {
    if (flight.current || !session?.signedIn || invalid || !info || (decision === 'approve' && !session.user)) return
    const controller = new AbortController()
    flight.current = controller
    setPending(decision)
    setFailure(null)
    try {
      const result = await api<{ redirect_to: string }>('/oauth/authorize', {
        method: 'POST', authenticated: true, body: { ...params, scope: info.scope, client_revision: info.revision, decision }, signal: controller.signal,
      })
      if (controller.signal.aborted) return
      if (!result || typeof result.redirect_to !== 'string' || !result.redirect_to) throw new Error('No destination')
      window.location.assign(result.redirect_to)
    } catch (error) {
      if (controller.signal.aborted) return
      flight.current = null
      setFailure(failureKind(error))
      setPending(null)
    }
  }

  const errorText = failure === 'changed' ? t('应用配置已变化，请重新加载并确认后继续。', 'The app configuration changed. Reload and review before continuing.')
    : failure === 'request'
    ? t('应用的登录请求无效。请回到应用重新开始。', 'The app sent an invalid request. Start sign-in again from the app.')
    : failure === 'disabled'
      ? t('此应用暂未开放授权登录，请稍后从应用重试。', 'Sign-in for this app is unavailable. Try again from the app later.')
      : failure === 'session'
        ? t('登录状态已过期，正在返回登录页。', 'Your session expired. Returning to sign-in.')
        : t('未收到授权结果。请检查网络后重试。', 'No response was confirmed. Check your connection and try again.')
  const SectionIcon = state === 'invalid' || state === 'unknown-account' ? CircleAlert : LoaderCircle
  const statusTitle = state === 'invalid' ? t('无法打开授权请求', 'Invalid sign-in request')
    : state === 'unknown-account' ? t('无法确认当前账户', 'Could not confirm your account')
    : state === 'login' ? t('正在前往登录', 'Opening sign-in')
    : t('正在确认登录状态', 'Checking your session')
  const statusCopy = state === 'invalid' ? request.error && failureKind(request.error) === 'unknown' ? t('暂时无法读取应用信息，请重试。', 'Application information is temporarily unavailable. Try again.') : t('链接无效、应用不可用或未注册此回调地址。请回到发起登录的应用重新开始。', 'This link is invalid, the app is unavailable, or the callback is not registered. Start sign-in again from the app.')
    : state === 'unknown-account' ? t('暂时无法读取账户资料。请重新加载，确认身份后再授权。', 'Your profile is unavailable. Reload to check which account you are authorizing.')
    : state === 'login' ? t('登录后会回到这一步，由你决定是否授权。', 'After signing in, you’ll return here to decide whether to allow access.')
    : t('正在读取当前账户。此时不会向应用授权。', 'Reading your current account. No access is being granted.')

  return <section className="container consent-shell" aria-labelledby="consent-title">
    <article className="panel consent-card" data-consent-state={state}>
      <header className="consent-top">
        <span><KeyRound size={15} aria-hidden />{t('账户连接', 'Account connection')}</span>
        <small>OAuth 2.0</small>
      </header>
      {state === 'ready' ? <>
        <div className="consent-grid">
          <div className="consent-intro">
            <div className="consent-pair" aria-hidden="true">
              <span className="consent-stamp consent-stamp-site"><Image src={mark} alt="" width={36} height={36} unoptimized /></span>
              <span className="consent-bridge"><i /><ArrowRight size={15} /></span>
              <span className="consent-stamp consent-stamp-app"><ClientIcon size={29} strokeWidth={1.55} /></span>
            </div>
            <h1 id="consent-title">{t('登录到 ', 'Sign in to ')}<bdi>{client}</bdi></h1>
            <p className="consent-lead">{t('使用你的 ', 'Use your ')}<bdi>{siteName}</bdi>{t(' 账户继续。', ' account to continue.')}</p>
            <div className="consent-account">
              <CircleUserRound size={25} strokeWidth={1.5} aria-hidden />
              <div><span>{t('当前账户', 'Current account')}</span><strong><bdi>{session?.user?.username}</bdi></strong></div>
            </div>
          </div>
          <div className="consent-access">
            <h2>{t('应用可读取', 'What the app can read')}</h2>
            <ul>
              <li><Fingerprint aria-hidden /><div><strong>{t('账户身份', 'Account identity')}</strong>
                <p>{sharesProfile ? t('账户 ID、用户名及已设置的头像。', 'Account ID, username and avatar, if set.') : t('账户的唯一 ID。', 'Your unique account ID.')}</p></div></li>
              {sharesEmail && <li><Mail aria-hidden /><div><strong>{t('电子邮箱', 'Email address')}</strong>
                <p>{t('邮箱地址及其验证状态。', 'Your email address and its verification status.')}</p></div></li>}
              {sharesProfile && <><li><Gauge aria-hidden /><div><strong>{t('等级与配额', 'Tier and quotas')}</strong>
                <p>{t('账户等级、域名配额、等级基础配额及建议邮箱配额。', 'Account tier, domain quota, base tier quota and suggested mail quota.')}</p></div></li>
              <li><Link2 aria-hidden /><div><strong>{t('关联的 NodeLoc 账户', 'Linked NodeLoc account')}</strong>
                <p>{t('仅在已关联时，提供 NodeLoc ID 和等级。', 'NodeLoc ID and tier, only if linked.')}</p></div></li></>}
            </ul>
          </div>
        </div>
        <footer className="consent-bottom">
          <p className="consent-boundary"><LockKeyhole size={15} aria-hidden />{t('不会共享密码，也不授予域名管理权限。', 'No password sharing or permission to manage domains.')}</p>
          {failure && <p role="alert" className="consent-error"><CircleAlert size={17} aria-hidden />{errorText}{failure === 'changed' && <button className="button" onClick={() => window.location.reload()}>{t('重新加载','Reload')}</button>}</p>}
          <div className="consent-actions">
            <button type="button" className="button button-quiet consent-deny" disabled={busy} onClick={() => decide('deny')}>
              {pending === 'deny' ? <LoaderCircle className="consent-spin" aria-hidden /> : <X aria-hidden />}
              {pending === 'deny' ? t('正在取消', 'Cancelling') : t('取消', 'Cancel')}
            </button>
            <button type="button" className="button button-primary" disabled={busy} onClick={() => decide('approve')}>
              {pending === 'approve' ? t('正在授权', 'Authorizing') : t('授权并继续', 'Allow and continue')}
              {pending === 'approve' ? <LoaderCircle className="consent-spin" aria-hidden /> : <ArrowRight aria-hidden />}
            </button>
          </div>
          {host && <p className="consent-return">{t('完成后返回', 'Return destination')} <bdi dir="ltr">{host}</bdi></p>}
        </footer>
      </> : <div className="consent-state" role={['invalid', 'unknown-account'].includes(state) ? 'alert' : 'status'}>
        <span className="consent-state-icon"><SectionIcon size={25} className={['checking','login'].includes(state) ? 'consent-spin' : ''} aria-hidden /></span>
        <h1 id="consent-title">{statusTitle}</h1><p>{statusCopy}</p>
        {state === 'invalid' && !!request.error && failureKind(request.error) === 'unknown' && <button className="button" onClick={request.reload}><RotateCw size={16} />{t('重试','Retry')}</button>}
        {state === 'unknown-account' && <div className="consent-actions">
          <button type="button" className="button button-quiet" disabled={busy} onClick={() => decide('deny')}>{pending === 'deny' ? <LoaderCircle className="consent-spin" aria-hidden /> : <X aria-hidden />}{pending === 'deny' ? t('正在取消', 'Cancelling') : t('取消', 'Cancel')}</button>
          <button type="button" className="button button-primary" disabled={busy} onClick={() => window.location.reload()}><RotateCw aria-hidden />{t('重新加载', 'Reload')}</button>
        </div>}
        {state === 'unknown-account' && failure && <p className="consent-error">{errorText}</p>}
      </div>}
      {busy && <span className="consent-sr-only" role="status">{pending === 'approve' ? t('正在提交授权，请稍候。', 'Submitting approval. Please wait.') : t('正在取消授权，请稍候。', 'Submitting cancellation. Please wait.')}</span>}
    </article>
  </section>
}
