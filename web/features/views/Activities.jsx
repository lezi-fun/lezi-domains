'use client'

import { useCallback, useEffect, useRef, useState } from 'react'
import { ArrowUpRight, CalendarCheck, Check, CircleAlert, Flame, Gift, Github, ShieldCheck, Ticket, RefreshCw } from 'lucide-react'
import Link from '@/components/route-link'
import { useUi } from '@/components/providers'
import { useToast } from '@/features/hooks'
import axios from '../utils/axios'
import PageHeader from '../components/ui/PageHeader'
import styles from './activity.module.css'

const prefix = '/api/activity'
const cfURL = 'https://challenges.cloudflare.com/turnstile/v0/api.js?render=explicit'
let turnstileLoading
function loadTurnstile() {
  if (window.turnstile?.render) return Promise.resolve(window.turnstile)
  if (!turnstileLoading) turnstileLoading = new Promise((resolve, reject) => {
    const script = document.createElement('script')
    let timer
    function fail() { clearTimeout(timer); script.remove(); reject(new Error('Turnstile unavailable')) }
    script.src = cfURL
    script.async = true
    script.defer = true
    script.onload = () => {
      clearTimeout(timer)
      if (window.turnstile?.render) resolve(window.turnstile)
      else fail()
    }
    script.onerror = fail
    timer = setTimeout(fail, 12000)
    document.head.append(script)
  }).catch(e => { turnstileLoading = undefined; throw e })
  return turnstileLoading
}

function Challenge({ sitekey, theme, onToken, nonce, t, busy }) {
  const node = useRef(null)
  const [size, setSize] = useState(null)
  const [status, setStatus] = useState('loading')
  const [retry, setRetry] = useState(0)
  // Flexible Turnstile needs 300 CSS pixels; never crop or scale its iframe.
  // Measure the host, not the viewport: the panel also lives in a desktop grid.
  useEffect(() => {
    const container = node.current
    if (!container) return
    function measure(width) {
      if (width > 0) setSize(width >= 300 ? 'flexible' : 'compact')
    }
    const update = () => measure(container.getBoundingClientRect().width)
    update()
    if (typeof ResizeObserver === 'undefined') {
      window.addEventListener('resize', update)
      return () => window.removeEventListener('resize', update)
    }
    const observer = new ResizeObserver(([entry]) => measure(entry.contentRect.width))
    observer.observe(container)
    return () => observer.disconnect()
  }, [])
  useEffect(() => {
    if (!size || !sitekey || !node.current) return
    let disposed = false, widgetId, client
    const timeout = setTimeout(() => { if (!disposed) setStatus(x=>x==='loading'?'error':x) }, 16000)
    const container = node.current
    function failed() { if (!disposed) { onToken('');setStatus('error') } }
    onToken('')
    setStatus('loading')
    loadTurnstile().then(api => {
      if (disposed) return
      client = api
      widgetId = api.render(container, {
        sitekey,
        action: 'daily_checkin',
        theme,
        size,
        appearance: 'always',
        callback: token => { if (!disposed) {onToken(token); setStatus('ready')} },
        'error-callback': failed,
        'expired-callback': failed,
        'timeout-callback': failed,
      })
      clearTimeout(timeout)
      // A widget awaiting interaction is not yet a verified submission.
      setStatus(x=>x==='loading'?'shown':x)
    }).catch(failed)
    return () => {
      disposed = true
      clearTimeout(timeout)
      if (client && widgetId != null) try { client.remove(widgetId) } catch {}
      onToken('')
    }
  }, [sitekey, theme, onToken, nonce, retry, size])
  return <div className={styles.challenge}>
    <div ref={node} className={styles.widget} data-testid="activity-turnstile" />
    {status === 'loading' && <p role="status" className={styles.sub}>{t('正在加载安全验证…','Loading security verification…')}</p>}
    {status === 'error' && <div className={styles.actions}>
      <span className={styles.sub} role="alert">{t('安全验证未完成或已失效。请重新验证。','Security verification is incomplete or expired. Verify again.')}</span>
      <button type="button" className="btn btn-ghost btn-sm" disabled={busy} onClick={()=>setRetry(v=>v+1)}><RefreshCw size={14}/>{t('刷新验证','Refresh verification')}</button>
    </div>}
  </div>
}

function Notice({ children, alert = false }) {
  return <div role={alert?'alert':undefined} className={styles.notice} data-alert={alert}><CircleAlert size={17} aria-hidden/>{children}</div>
}

export function activityError(error, t) {
  const status = error?.response?.status
  if (status === 400) return t('请求或验证未通过，请检查后重试。','Request or verification was rejected. Check and retry.')
  if (status === 403) return t('此活动需要已验证邮箱且状态正常的账户。','This activity requires an active account with verified email.')
  if (status === 409) return t('活动配置或状态已变化，请刷新后重新操作。','Activity configuration or state changed. Refresh before trying again.')
  if (status === 429) return t('请勿重复提交，稍后重新验证。','Too many or repeated attempts. Verify again later.')
  if (status === 503) return t('验证服务暂时不可用，请稍后再试。','Verification is temporarily unavailable. Try again later.')
  return t('操作结果尚未确认，请刷新核对后重试。','The result is unconfirmed. Refresh to check before retrying.')
}

export function rewardName(rule, t) {
  const names = {
    daily: t('每日签到','Daily check-in'),
    first: t('首次签到','First check-in'),
    streak: t('连续 '+rule.threshold+' 天','Streak · '+rule.threshold+' days'),
    total: t('累计 '+rule.threshold+' 天','Total · '+rule.threshold+' days'),
    github: t('GitHub 活动','GitHub activity'),
  }
  return names[rule.kind] || t('活动奖励','Activity reward')
}

function Scene({ scene, t }) {
  return scene==='registration'?t('注册适用','Registration'):scene==='renewal'?t('续费适用','Renewal'):t('注册及续费','Registration & renewal')
}

function RewardValue({ amount, language }) {
  const value = Number(amount)
  return <span className={styles.amount}>{Number.isFinite(value)?value.toLocaleString(language,{maximumFractionDigits:2}):'—'} NL</span>
}

function Status({ on, children }) { return <span className={styles.status} data-on={on}>{children}</span> }

function Calendar({ info, language, t }) {
  const dates = new Set(info.days || [])
  // Parse the server's calendar day as a UTC civil date, not the user's local clock.
  const today = new Date(info.today+'T00:00:00Z')
  if (!Number.isFinite(today.getTime())) return null
  const days = Array.from({length:7}, (_,index)=>{
    const date = new Date(today)
    date.setUTCDate(date.getUTCDate() + index - 6)
    return date
  })
  return <div className={styles.calendar} aria-label={t('最近七天签到','Check-ins in the last seven days')}>{days.map(date=>{
    const day=date.toISOString().slice(0,10), done=dates.has(day), isToday=day===info.today
    return <div key={day} className={styles.day} data-checked={done} data-today={isToday} aria-label={day+' '+(done?t('已签到','Checked in'):t('未签到','Not checked in'))} title={day}>
      <span>{isToday?t('今天','Today'):date.toLocaleDateString(language,{weekday:'short',timeZone:'UTC'})}</span>
      {done?<Check aria-hidden strokeWidth={2.2}/>:<span aria-hidden>{date.getUTCDate()}</span>}
    </div>
  })}</div>
}

function RewardRules({ info, language, t }) {
  const rules = Array.isArray(info.rules)?info.rules:[]
  const rewards = Array.isArray(info.rewards)?info.rewards:[]
  function state(rule) {
    const threshold=rule.threshold||1
    const earned = rule.kind==='daily'?rewards.some(r=>r.kind==='daily' && r.day===info.today):(info.earned_milestones||[]).includes(rule.kind+':'+threshold)||rewards.some(r=>r.kind===rule.kind&&r.threshold===threshold)
    const progress=rule.kind==='streak'?info.streak:rule.kind==='total'?info.total:rule.kind==='first'?Math.min(info.total,1):Number(info.checked_in)
    return { earned, progress:Math.max(0,Math.min(progress||0,threshold)), threshold }
  }
  return <section className={styles.section} aria-label={t('签到奖励','Check-in rewards')}>
    <div className={styles.heading}><span className={styles.symbol}><Gift size={20}/></span><div><h2>{t('签到奖励','Reward milestones')}</h2><p className={styles.sub}>{t('达到条件后自动领取到券包。','Earn coupons automatically when you reach a milestone.')}</p></div></div>
    {!rules.length?<p className={styles.sub}>{t('当前没有配置签到奖励。','No check-in rewards are configured.')}</p>:
      <ul className={styles.rulelist}>{rules.map(rule=>{
        const {earned,progress,threshold}=state(rule)
        return <li key={rule.kind+':'+threshold} className={styles.milestone}>
          <div><strong>{rewardName(rule,t)} {earned&&<Check size={13} className={styles.rewardIcon} style={{display:'inline',verticalAlign:'middle'}}/>}</strong>
            {rule.kind==='first'&&!earned&&info.total>0&&<small>{t('首次签到已完成；奖励规则不会追溯发放。','First check-in already completed; this reward is not retroactive.')}</small>}
            <small>{t('可用 '+rule.uses+' 次 · '+rule.expiry_days+' 天内有效',' '+rule.uses+(rule.uses===1?' use':' uses')+' · '+rule.expiry_days+(rule.expiry_days===1?' day validity':' days validity'))} · <Scene scene={rule.scene} t={t}/> · {rule.stackable?t('可叠加','Stackable'):t('不可叠加','Not stackable')}</small>
            {['streak','total'].includes(rule.kind)&&!earned&&<><span className={styles.progress} role="progressbar" aria-label={rewardName(rule,t)} aria-valuemin={0} aria-valuemax={threshold} aria-valuenow={progress}><span style={{width:(100*progress/threshold)+'%'}}/></span><small>{progress} / {threshold} {t('天','days')}</small></>}
          </div><RewardValue amount={rule.amount} language={language}/>
        </li>
      })}</ul>}
  </section>
}

function useActivityResource(url) {
  const [data,setData]=useState(null),[loading,setLoading]=useState(true),[error,setError]=useState(false),[version,setVersion]=useState(0)
  useEffect(()=>{
    setLoading(true);setError(false)
    const controller=new AbortController()
    axios.get(url,{signal:controller.signal}).then(({data})=>{if(!controller.signal.aborted)setData(data)}).catch(()=>{if(!controller.signal.aborted){setData(null);setError(true)}}).finally(()=>{if(!controller.signal.aborted)setLoading(false)})
    return ()=>controller.abort()
  },[url,version])
  const reload=useCallback(()=>setVersion(v=>v+1),[])
  return {data,setData,loading,error,reload}
}

export function validRepositoryURL(raw) {
  try { const url=new URL(raw); return url.origin==='https://github.com' && /^\/[A-Za-z0-9_.-]+\/[A-Za-z0-9_.-]+\/?$/.test(url.pathname) && !url.search && !url.hash && !url.username && !url.password ? url.href : null } catch {return null}
}

function GitHubActivity({resource}) {
  const { t }=useUi()
  const [busy,setBusy]=useState(false),[error,setError]=useState('')
  const locked=useRef(false)
  const {data,loading,reload}=resource
  if(loading||resource.error) return <section className={styles.section}><p className={styles.sub}>{loading?t('正在加载其他活动…','Loading other activities…'):t('其他活动暂时无法加载。','Could not load other activities.')}</p>{resource.error&&<button className="btn btn-ghost" onClick={reload}>{t('重试','Retry')}</button>}</section>
  if(!data?.enabled) return null
  const repository=validRepositoryURL(data.repository_url)
  async function authorize(purpose) {
    if (locked.current||!repository) return
    locked.current=true;setBusy(true);setError('')
    try {
      const {data}=await axios.post(prefix+'/github/start',{purpose})
      const url=new URL(data.authorization_url)
      if(url.origin!=='https://github.com'||url.pathname!=='/login/oauth/authorize'||url.username||url.password) throw Error('Invalid authorization URL')
      window.location.assign(url.href)
    } catch(e) {
      setError(activityError(e,t));locked.current=false;setBusy(false)
    }
  }
  return <section className={styles.section}>
    <div className={styles.heading}><span className={styles.symbol}><Github size={20}/></span><div><h2>{t('GitHub 项目活动','GitHub project activity')}</h2><p className={styles.sub}>{t('符合活动条件，可领取一次 50 NL 折扣券。','Eligible participants can receive one 50 NL discount coupon.')}</p></div><Status on={!!data.claimed}>{data.claimed?t('已领取','Claimed'):t('可参与','Available')}</Status></div>
    <div data-testid="activity-github-status" className={data.bound?styles.done:styles.notice}>{data.bound?<Check size={16}/>:<ShieldCheck size={17}/>}<div>{data.bound?t('已绑定 GitHub 账号','GitHub account linked')+(data.login?' · @'+data.login:''):t('参与活动前需要绑定 GitHub 账号。','A linked GitHub account is required to participate.')}</div></div>
    {!data.claimed&&<p className={styles.sub}>{t('活动仅对指定公开仓库进行只读核验。请自行决定是否收藏仓库；不会代你操作 Star，也不会保留你的 GitHub 访问令牌。','Only the specified public repository is checked, with read-only access. Decide for yourself whether to star it; FEOK will neither act on your behalf nor retain your GitHub access token.')}</p>}
    {repository&&<div className={styles.actions}><a href={repository} target="_blank" rel="noopener noreferrer" className="btn btn-outline"><Github size={16}/>{t('浏览项目','Visit project')}<ArrowUpRight size={14}/></a>
      {!data.claimed&&(!data.bound?<button type="button" data-testid="activity-github-bind" className="btn btn-primary" disabled={busy} onClick={()=>authorize('bind')}>{busy?t('正在授权…','Opening authorization…'):t('绑定 GitHub','Link GitHub')}</button>:<button type="button" data-testid="activity-github-claim" className="btn btn-primary" disabled={busy} onClick={()=>authorize('claim')}>{busy?t('正在授权…','Opening authorization…'):t('授权只读核验并领取','Authorize read-only check & claim')}</button>)}</div>}
    {!repository&&<Notice alert>{t('项目地址尚未配置。','The project URL is not configured.')}</Notice>}
    {error&&<Notice alert>{error}</Notice>}
    {data.claimed&&<Link className={styles.link} href="/coupons">{t('在优惠券中心查看','View in coupon wallet')}</Link>}
  </section>
}

export default function Activities() {
  const { t,language,theme }=useUi()
  const toast=useToast()
  const activity=useActivityResource(prefix)
  const github=useActivityResource(prefix+'/github')
  const { data:info,loading,reload }=activity
  const [token,setToken]=useState(''),[nonce,setNonce]=useState(0),[busy,setBusy]=useState(false),[error,setError]=useState(''),[granted,setGranted]=useState([])
  const inFlight=useRef(false)

  // Use the server date; re-read when the tab returns or the server's day changes.
  useEffect(()=>{
    const refresh=()=>{if(document.visibilityState==='visible'&&!inFlight.current)reload()}
    const timer=setInterval(refresh, 60000)
    window.addEventListener('focus',refresh)
    return ()=>{clearInterval(timer);window.removeEventListener('focus',refresh)}
  },[reload])

  async function checkIn() {
    if(!token||!info?.available||info.checked_in||inFlight.current)return
    inFlight.current=true;setBusy(true);setError('')
    try{
      const {data}=await axios.post(prefix+'/checkin',{token})
      if(!data.checked_in)throw Error('not confirmed')
      activity.setData(data)
      setGranted(Array.isArray(data.granted)?data.granted:[])
      toast?.success(data.granted?.length?t('签到完成，奖励已存入券包！','Checked in! Rewards are in your wallet.'):t('今日签到成功','Checked in for today'))
    }catch(e){setError(activityError(e,t));reload()}
    finally{setToken('');setNonce(v=>v+1);inFlight.current=false;setBusy(false)}
  }

  return <main className={'y-page '+styles.root}>
    <PageHeader eyebrow={t('账户权益','ACCOUNT BENEFITS')} title={t('活动中心','Activity center')} description={t('每日签到、积累里程碑，让每一次参与都有记录。','Check in daily, reach milestones, and keep track of your rewards.')} actions={<Link href="/coupons" className="btn btn-outline"><Ticket size={16}/>{t('我的券包','My coupons')}<ArrowUpRight size={14}/></Link>}/>
    {activity.error?<Notice alert>{t('活动暂时无法加载。','Could not load activities.')} <button type="button" className="text-button" onClick={reload}>{t('重试','Retry')}</button></Notice>:!info?<section className={styles.section}><p role="status" className={styles.sub}>{t('正在读取活动…','Loading activities…')}</p></section>:
    <>
      <div className={styles.dashboard}>
        <section className={styles.section} aria-busy={busy||loading}>
          <div className={styles.heading}><span className={styles.symbol}><CalendarCheck size={21}/></span><div><h2>{t('每日签到','Daily check-in')}</h2><p className={styles.sub}>{info.today} · {info.timezone}</p></div><span data-testid="activity-day-status"><Status on={info.checked_in||info.available}>{info.checked_in?t('已签到','Done'):info.available?t('待签到','Due'):t('未开放','Unavailable')}</Status></span></div>
          <div className={styles.metrics}>
            <div className={styles.metric}><small><Flame size={15}/>{t('连续签到','Current streak')}</small><strong data-testid="activity-streak">{info.streak??0}<span>{t('天',info.streak===1?'day':'days')}</span></strong></div>
            <div className={styles.metric}><small><CalendarCheck size={15}/>{t('累计签到','Total check-ins')}</small><strong data-testid="activity-total">{info.total??0}<span>{t('天',info.total===1?'day':'days')}</span></strong></div>
          </div>
          <Calendar info={info} language={language} t={t}/>
          {info.days?.length>0&&<details className={styles.daysHistory}><summary>{t('近期签到记录','Recent check-ins')}</summary><ul>{info.days.map(day=><li key={day}>{day}</li>)}</ul></details>}
          {info.checked_in?<div className={styles.done} role="status"><Check size={18}/>{t('今日已签到，明天再来吧。','You are checked in for today. See you tomorrow.')}</div>:info.available?
            <div className={styles.checkinControls}><Challenge sitekey={info.sitekey} theme={theme} onToken={setToken} nonce={nonce} t={t} busy={busy}/>
            <button type="button" className="btn btn-primary" data-testid="activity-checkin" disabled={!token||busy||loading} onClick={checkIn}>{busy?<RefreshCw className="animate-spin" size={17}/>:<CalendarCheck size={17}/>} {busy?t('正在签到…','Checking in…'):t('完成签到','Check in')}</button>
            <p className={styles.sub}>{t('签到需要通过 Cloudflare Turnstile；每日按站点时区计算。','Cloudflare Turnstile verification is required. Check-ins follow the site time zone.')}</p></div>:
            <Notice>{info.enabled?t('安全验证还未就绪，请稍后再来。','Security verification is not ready. Check back later.'):t('签到活动尚未开启。','The check-in program is not active.')}</Notice>}
          {error&&<Notice alert>{error}<button type="button" className="text-button" onClick={()=>{setError('');reload()}}>{t('刷新','Refresh')}</button></Notice>}
          {granted.length>0&&<div className={styles.done+' '+styles.newReward}><Gift size={18}/><div>{t('本次获得 '+granted.length+' 张优惠券。','Earned '+granted.length+(granted.length===1?' coupon.':' coupons.'))} <Link href="/coupons" className={styles.link}>{t('查看券包','View wallet')}</Link></div></div>}
        </section>
        <RewardRules info={info} language={language} t={t}/>
      </div>
      <section className={styles.section} data-testid="activity-rewards">
        <div className={styles.heading}><span className={styles.symbol}><Ticket size={20}/></span><div><h2>{t('奖励记录','Your rewards')}</h2><p className={styles.sub}>{t('已发放的活动券可在优惠券中心查看有效期和剩余次数。','Open your coupon wallet for validity dates and remaining uses.')}</p></div></div>
        {!info.rewards?.length?<p className={styles.sub}>{t('还没有获得签到奖励。','You have not earned any check-in rewards yet.')}</p>:<ul className={styles.rulelist}>{info.rewards.map((reward,i)=><li className={styles.historyrow} key={reward.coupon_id||i}><Gift size={18} className={styles.rewardIcon}/><div><strong>{rewardName(reward,t)}</strong><small>{reward.day||''}</small></div><RewardValue amount={reward.amount} language={language}/><Link href="/coupons" className={styles.link}>{t('券包','Wallet')}<ArrowUpRight size={13} style={{display:'inline'}}/></Link></li>)}</ul>}
      </section>
    </>}
    <GitHubActivity resource={github}/>
  </main>
}
