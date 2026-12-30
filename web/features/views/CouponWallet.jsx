'use client'
import Link from 'next/link'
import { useCallback, useEffect, useState } from 'react'
import { Ticket, Layers2, Clock3, ArrowUpRight, SlidersHorizontal, Sparkles } from 'lucide-react'
import { useI18n } from '@/features/hooks'
import axios from '../utils/axios'
import { bestCouponCombo } from './coupon-best'
import styles from './coupon-wallet.module.css'

export function useCouponText(){
 const {locale}=useI18n()
 return locale.value?.startsWith('zh')?(zh,en)=>zh:(zh,en)=>en
}
export function walletError(message,zh){
 if(!zh||!message)return message
 const messages={
 'Coupon not found':'未找到这个券码，请检查后再试。','No uses remaining':'这张券已经没有可用次数了。','All claims have been redeemed':'这批券已被领完。','Coupon is inactive, not yet valid or expired':'该券已停用，或不在有效期内。','Coupon is not valid for this order':'这张券不适用于当前后缀、服务商或年期。','The quote changed; review the new total':'价格已变动，请重新选择优惠券并核对金额。','Remove the coupon that adds no discount':'有一张券已无法继续抵扣，请将它移出本单。','No uses remaining; check your pending orders':'该券暂无可用次数，请查看是否被待付款订单占用。','A selected coupon can only be used on its own':'所选券中有一张限单独使用。','Redeem this coupon in your wallet first':'请先在优惠券中心兑换这张券。','This selection leaves a fractional energy total. No enabled method supports that amount; choose a different coupon.':'所选优惠券折后含小数，本站当前通道仅支持整数能量。请换一张券，不会占用本次次数。','Coupon service unavailable; please retry':'优惠券服务暂时不可用，请稍后再试。','Invalid coupon code':'请输入有效券码。'}
 return messages[message]||message
}
const isQuota=c=>c.discount_type==='quota_increase'
const stack=c=>!isQuota(c)&&!!c.rules?.stackable
export function walletBenefit(c,t) {
 return isQuota(c)?t('域名额度 +','Domain quota +')+c.quota_increase:c.discount_type==='percentage'?t('减免 ','Save ')+c.discount_value+'%':t('减 ','Save ')+c.discount_value+t(' 能量',' energy')
}
function sceneName(s,t){return s==='registration'?t('域名注册','Registration'):s==='renewal'?t('域名续费','Renewal'):t('域名注册、续费','Registration & renewal')}
export function walletScopes(c,t){
 if(isQuota(c))return [t('账户额度 · 兑换时生效','Account quota · applied on redemption')]
 const r=c.rules||{},parts=[sceneName(c.code.toUpperCase()==='MEETLEZIDOMAIN'?'registration':r.scene,t)]
 if(r.suffixes?.length)parts.push(r.suffixes.join(' / '))
 if(r.providers?.length)parts.push(t('服务商：','Provider: ')+r.providers.join(' / '))
 if(r.years)parts.push(r.years+t(' 年期',' year term'))
 if(r.term)parts.push(r.term==='lifetime'?t('限永久','Lifetime only'):t('仅年期','Annual terms only'))
 if(c.code.toUpperCase()==='NOXCPN')parts.push(t('仅 noxc.uk / v-1.top · 10 年 · 不含永久','Only noxc.uk / v-1.top · 10 years · no lifetime'))
 return parts
}
function unavailable(c,ctx,t){
 if(isQuota(c))return t('额度券不用于支付','Account quota only')
 if(!c.available)return t('当前不可用','Unavailable')
 const r=c.rules||{},code=c.code.toUpperCase(),suffix=ctx.root?.domain?.toLowerCase()
 if((r.scene&&r.scene!==ctx.scene)||(code==='MEETLEZIDOMAIN'&&ctx.scene==='renewal'))return t('不适用此场景','Not valid for this action')
 if((r.suffixes?.length&&!r.suffixes.some(s=>s.toLowerCase()===suffix))||(r.providers?.length&&!r.providers.some(p=>p.toLowerCase()===(ctx.root?.provider||'local').toLowerCase())))return t('不适用此后缀或服务商','Not valid for this suffix or provider')
 if((r.years&&(ctx.life||ctx.years!==r.years))||(r.term==='annual'&&ctx.life)||(r.term==='lifetime'&&!ctx.life)||(code==='NOXCPN'&&(!['noxc.uk','v-1.top'].includes(suffix)||ctx.life||ctx.years!==10)))return t('不适用此后缀或年期','Not valid for this suffix or term')
 return ''
}
export function couponDisplayName(c,t){
 if(!c?.activity_source)return c?.code||'—'
 const kinds={daily:t('每日签到奖励','Daily check-in reward'),first:t('首次签到奖励','First check-in reward'),streak:t('连续签到奖励','Streak reward'),total:t('累计签到奖励','Cumulative reward'),github:t('GitHub 活动奖励','GitHub activity reward')}
 return kinds[c.activity_source]||t('活动奖励','Activity reward')
}
const countText=(v,t)=>v==null?t('不限','Unlimited'):v
export function WalletTicket({c}){
 const t=useCouponText(),now=Date.now()
 let status=c.available?t('可用','Available'):!c.is_active?t('已停用','Disabled'):Date.parse(c.valid_until)<now?t('已过期','Expired'):Date.parse(c.valid_from)>now?t('未开始','Not started'):t('暂无可用次数','No uses available')
 return <article className={styles.ticket} data-active={c.available}>
   <div className={styles.top}><span className={styles.code}><Ticket size={15}/>{couponDisplayName(c,t)}</span><span className={styles.status}>{status}</span></div>
   <strong className={styles.benefit}>{walletBenefit(c,t)}</strong>
   {c.activity_source?<p>{t('活动奖励已自动放入券包，无需兑换券码。','This activity reward was added to your wallet automatically.')}</p>:c.description&&<p>{c.description}</p>}
   <div className={styles.scopes}><SlidersHorizontal size={14}/><span>{walletScopes(c,t).join(' · ')}</span></div>
   <div className={styles.scopes}>{stack(c)?<Layers2 size={14}/>:<Ticket size={14}/>}<span>{stack(c)?t('可与其他可叠加券同用','Stacks with other stackable coupons'):isQuota(c)?t('每个账户限一次','Once per account'):t('限单独使用','Use on its own')}</span></div>
   <div className={styles.scopes}><Clock3 size={14}/><span>{Date.parse(c.valid_from)>now&&t('生效于 ','Starts ')+new Date(c.valid_from).toLocaleDateString()+' · '}{c.valid_until?t('有效至 ','Expires ')+new Date(c.valid_until).toLocaleDateString():t('无固定到期日','No fixed expiry')}</span></div>
   <footer><span>{t('可用次数','Uses left')} <b>{countText(c.remaining,t)}</b></span><small>{t('已用 ','Used ')}{c.used} · {t('待付款占用 ','Reserved ')}{c.reserved}</small></footer>
 </article>
}
export function useWallet(enabled=true){
 const [list,setList]=useState([]),[error,setError]=useState(''),[loading,setLoading]=useState(true),[seq,setSeq]=useState(0)
 const refresh=useCallback(()=>setSeq(v=>v+1),[])
 useEffect(()=>{if(!enabled)return;const ac=new AbortController();setLoading(true);setError('');axios.get('/api/coupons/wallet',{signal:ac.signal}).then(({data})=>{if(!Array.isArray(data.coupons))throw Error('Invalid wallet');if(!ac.signal.aborted)setList(data.coupons)}).catch(e=>{if(!ac.signal.aborted)setError(e.response?.data?.error||e.message)}).finally(()=>{if(!ac.signal.aborted)setLoading(false)});return ()=>ac.abort()},[enabled,seq])
 return {list,loading,error,refresh}
}
export function CouponChooser({ids,onChange,root,scene,years,life,busy,basePrice}){
 const t=useCouponText(),w=useWallet(),rows=w.list.filter(c=>!isQuota(c)), picked=rows.filter(c=>ids.includes(c.id))
 const [autoNote,setAutoNote]=useState('')
 const toggle=c=>{setAutoNote('');if(ids.includes(c.id)){onChange(ids.filter(x=>x!==c.id));return}
   if(!stack(c)||picked.some(x=>!stack(x)))onChange([c.id]);else onChange([...ids,c.id])}
 const eligible=rows.filter(c=>!unavailable(c,{root,scene,years,life},t))
 const autoPick=()=>{const best=bestCouponCombo(eligible,basePrice)
   if(!best){setAutoNote(t('当前没有可用于本单的优惠券。','No coupon can be used on this order.'));return}
   const same=best.ids.length===ids.length&&best.ids.every(id=>ids.includes(id))
   setAutoNote(same?t('当前已是最佳组合，预计减 ','Already the best combination, saving ')+(best.discountMinor/100)+t(' 能量。',' energy.')
     :t('已自动选择 ','Auto-selected ')+best.ids.length+t(' 张，预计减 ',' coupon(s), saving ')+(best.discountMinor/100)+t(' 能量。',' energy.'))
   if(!same)onChange(best.ids)}
 return <fieldset className={styles.chooser} disabled={busy} aria-busy={w.loading}>
 <legend><Ticket size={17}/>{t('使用优惠券','Use coupons')}</legend>
 <p>{t('可叠加券可以多选；选择单用券会替换当前选择。先按比例减免，再减固定金额。','Combine stackable coupons or choose one exclusive coupon. Percentage discounts apply before fixed amounts.')}</p>
 {w.loading?<p role="status">{t('正在读取券包…','Loading wallet…')}</p>:w.error?<button type="button" className="btn btn-ghost btn-sm" onClick={w.refresh}>{t('券包加载失败，重试','Wallet unavailable. Retry')}</button>:rows.length===0?<p>{t('还没有折扣券，可不使用优惠券继续。','No discount coupons yet. You can check out without one.')}</p>:rows.map(c=>{const reason=unavailable(c,{root,scene,years,life},t), checked=ids.includes(c.id);return <label key={c.id} className={styles.select} data-checked={checked} data-disabled={!!reason&&!checked}>
   <input type="checkbox" checked={checked} disabled={!!reason&&!checked} onChange={()=>toggle(c)}/><span><strong>{couponDisplayName(c,t)} · {walletBenefit(c,t)}</strong><small>{walletScopes(c,t).join(' · ')} · {t('剩余 ','Left ')}{countText(c.remaining,t)}</small></span><span className={styles.tag}>{reason||(stack(c)?t('可叠加','Stackable'):t('单用','Exclusive'))}</span>
 </label>})}
 <div className={styles.tools}><Link href="/coupons">{t('前往优惠券中心兑换','Redeem in coupon wallet')}<ArrowUpRight size={13}/></Link><span className={styles.toolActions}>{eligible.length>0&&<button type="button" className={styles.autoPick} disabled={busy||w.loading||!(basePrice>0)} onClick={autoPick}><Sparkles size={14}/>{t('自动选择最佳组合','Auto-select best combination')}</button>}{ids.length>0&&<button type="button" onClick={()=>{setAutoNote('');onChange([])}}>{t('清除选择','Clear selection')}</button>}</span></div>
 {autoNote&&<p role="status" className={styles.autoNote}>{autoNote}</p>}
 </fieldset>
}

export function CampaignFields({rules,quota,reusable,onChange}){
 const t=useCouponText(),r=rules||{}
 const put=(k,v)=>onChange({...r,[k]:v}),field=(label,key,opts)=><label>{label}<select className="select select-bordered w-full" value={r[key]||''} onChange={e=>put(key,e.target.value)}>{opts.map(([v,n])=><option key={v} value={v}>{n}</option>)}</select></label>
 return <fieldset className={styles.rules}><legend>{t('兑换与使用规则','Redemption and eligibility')}</legend>
 <label>{t('可领取账户数（0 为不限）','Maximum claiming accounts (0: unlimited)')}<input className="input input-bordered w-full" type="number" min="0" step="1" value={r.max_claims||0} onChange={e=>put('max_claims',Number(e.target.value))}/></label>
 {!quota&&<><label style={{display:'flex',alignItems:'center',gap:'.5rem'}}><input type="checkbox" checked={!!r.stackable} onChange={e=>put('stackable',e.target.checked)}/>{t('允许与其他可叠加券同用','Allow combining with other stackable coupons')}</label>
 {reusable&&<label>{t('每个账户可用次数（0 为不限）','Uses per account (0: unlimited)')}<input type="number" min="0" step="1" className="input input-bordered w-full" value={r.per_user||0} onChange={e=>put('per_user',Number(e.target.value))}/></label>}
 {field(t('使用场景','Usage scenario'),'scene',[['',t('域名注册及续费','Registration and renewal')],['registration',t('仅注册','Registration only')],['renewal',t('仅续费','Renewal only')]])}
 {field(t('计费周期','Billing term'),'term',[['',t('不限','Any')],['annual',t('仅年期','Annual terms')],['lifetime',t('仅永久','Lifetime only')]])}
 {r.term!=='lifetime'&&<label>{t('指定年数（0 为不限）','Required years (0: any)')}<input className="input input-bordered w-full" type="number" min="0" max="10" value={r.years||0} onChange={e=>put('years',Number(e.target.value))}/></label>}
 {['suffixes','providers'].map(k=><label key={k}>{k==='suffixes'?t('限域名后缀（逗号分隔）','Allowed suffixes (comma separated)'):t('限服务商 ID（逗号分隔）','Allowed provider IDs (comma separated)')}<input className="input input-bordered w-full" placeholder={t('留空表示不限','Leave empty for all')} value={Array.isArray(r[k])?r[k].join(','):r[k]||''} onChange={e=>put(k,e.target.value)}/></label>)}</>}
 </fieldset>
}
export function payloadRules(form){
 const r=form.rules||{},parse=v=>Array.isArray(v)?v:(v||'').split(/[,，\s]+/).map(s=>s.trim().toLowerCase()).filter(Boolean)
 if(form.discount_type==='quota_increase')return {max_claims:r.max_claims||0}
 return {...r,per_user:form.is_reusable?r.per_user||0:0,years:r.term==='lifetime'?0:r.years||0,providers:parse(r.providers),suffixes:parse(r.suffixes)}
}
