'use client'
import {useEffect,useState} from 'react'
import Link from '@/components/route-link'
import {Ticket, Plus, CalendarCheck} from 'lucide-react'
import {useToast} from '@/features/hooks'
import axios from '../utils/axios'
import PageHeader from '../components/ui/PageHeader'
import {useWallet,useCouponText,WalletTicket,walletError,couponDisplayName} from './CouponWallet'
import styles from './coupon-wallet.module.css'

export default function Coupons(){
 const t=useCouponText(),toast=useToast(),wallet=useWallet()
 const [code,setCode]=useState(''),[saving,setSaving]=useState(false),[error,setError]=useState(''),[history,setHistory]=useState(null),[sequence,setSequence]=useState(0)
 useEffect(()=>{const ac=new AbortController();axios.get('/api/coupons/my-usage',{signal:ac.signal}).then(({data})=>{if(!ac.signal.aborted)setHistory(data.usages||[])}).catch(()=>{if(!ac.signal.aborted)setHistory(null)});return()=>ac.abort()},[sequence])
 async function redeem(e){e.preventDefault();if(!code.trim()||saving)return;setSaving(true);setError('')
  try{const {data}=await axios.post('/api/coupons/redeem',{code:code.trim()});setCode('');toast.success(data.already_claimed?t('这张券已在你的券包中','This coupon is already in your wallet'):data.quota_applied?t('额度已到账','Your account quota was increased'):t('优惠券已放入券包','Coupon added to your wallet'));wallet.refresh();setSequence(x=>x+1)}catch(err){setError(walletError(err.response?.data?.error,t(true,false))||t('兑换失败，请重试','Could not redeem this code. Try again.'))}finally{setSaving(false)}
 }
 return <main className={'y-page '+styles.hub}>
 <PageHeader eyebrow={t('账户权益','ACCOUNT BENEFITS')} title={t('优惠券中心','Coupon wallet')} description={t('在这里兑换券码；注册和续费时，直接从券包选择。','Redeem codes here, then select your coupons when registering or renewing a domain.')} actions={<Link href="/activity" className="btn btn-outline"><CalendarCheck size={16}/>{t('活动中心','Activities')}</Link>}/>
 <section className={'y-panel '+styles.redeem}><h2 className="y-h3">{t('兑换优惠券','Redeem a coupon')}</h2><form onSubmit={redeem}><label className="sr-only" htmlFor="wallet-code">{t('优惠券码','Coupon code')}</label><input id="wallet-code" className="input input-bordered font-mono" autoCapitalize="characters" autoComplete="off" spellCheck={false} maxLength={50} value={code} onChange={e=>setCode(e.target.value)} placeholder={t('输入优惠券码','Enter a coupon code')}/><button className="btn btn-primary" disabled={!code.trim()||saving}><Plus size={16}/>{saving?t('正在兑换…','Redeeming…'):t('兑换到券包','Redeem code')}</button></form>{error&&<p role="alert" className="text-y-danger-text text-sm">{error}</p>}<p className="y-field-hint">{t('折扣券在付款成功后扣次；额度券兑换立即生效。','Discounts are consumed on successful payment. Quota coupons apply immediately.')}</p></section>
 <section className="space-y-3"><h2 className="y-h3">{t('我的券包','My coupons')}</h2>{wallet.loading?<p role="status">{t('正在读取…','Loading…')}</p>:wallet.error?<button className="btn btn-outline" onClick={wallet.refresh}>{t('加载失败，重试','Could not load. Retry')}</button>:wallet.list.length?<div className={styles.deck}>{wallet.list.map(c=><WalletTicket key={c.id} c={c}/>)}</div>:<div className={styles.empty}><Ticket size={22}/><strong>{t('券包还是空的','Your wallet is empty')}</strong><p className="y-field-hint">{t('输入你收到的券码，就能在这里看到抵扣金额和使用条件。','Redeem a code to see its value and where you can use it.')}</p></div>}</section>
 {Array.isArray(history)&&history.length>0&&<details className={'y-panel '+styles.redeem}><summary>{t('使用记录','Usage history')} · {history.length}</summary><ul className="space-y-2">{history.map(u=><li key={u.id} className="text-sm"><strong>{couponDisplayName(u.coupon,t)}</strong> · {new Date(u.used_at).toLocaleDateString()} · {u.benefit_applied||t('已使用','Used')}</li>)}</ul></details>}
 </main>
}
