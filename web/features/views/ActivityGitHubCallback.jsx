'use client'

import { useEffect, useLayoutEffect, useRef, useState } from 'react'
import { Check, Github, CircleAlert, Loader2 } from 'lucide-react'
import { useUi } from '@/components/providers'
import Link from '@/components/route-link'
import axios from '../utils/axios'
import styles from './activity.module.css'

export default function ActivityGitHubCallback(){
  const {t,session,theme}=useUi()
  const captured=useRef(null),sent=useRef(false)
  const [ready,setReady]=useState(false),[status,setStatus]=useState('loading')
  // Strip sensitive OAuth arguments before loading any activity widget. Never
  // write them to persistent storage, put them in a login next URL or log them.
  useLayoutEffect(()=>{
    if(captured.current!==null)return
    const params=new URLSearchParams(location.search)
    const hasUnique=params.getAll('state').length===1&&params.getAll('code').length===1
    captured.current={state:hasUnique?params.get('state'):'',code:hasUnique?params.get('code'):'',denied:params.has('error')}
    history.replaceState(history.state,'',location.pathname)
    setReady(true)
  },[])
  useEffect(()=>{
    if(!ready||!session||sent.current)return
    sent.current=true
    const request=captured.current
    captured.current=null
    if(!session.signedIn){setStatus('signin');return}
    if(request?.denied){setStatus('denied');return}
    if(!request?.state||!request?.code||request.state.length>1024||request.code.length>4096){setStatus('invalid');return}
    axios.post('/api/activity/github/finish',{state:request.state,code:request.code}).then(({data})=>{
      const result=data?.status
      setStatus(['bound','claimed','already_claimed','not_starred'].includes(result)?result:'error')
    }).catch(()=>setStatus('error'))
  },[ready,session])
  const results={
    loading:t('正在确认 GitHub 授权…','Confirming GitHub authorization…'),
    bound:t('GitHub 账号绑定完成。返回活动中心继续参与。','GitHub account linked. Return to the activity center to continue.'),
    claimed:t('核验成功！50 NL 优惠券已到账。','Verified! Your 50 NL coupon is in your wallet.'),
    already_claimed:t('该活动奖励已领取，请在券包核对。','This reward has already been claimed. Check your wallet.'),
    not_starred:t('无法确认指定仓库已收藏（未收藏或 App 权限不足），本次未发放优惠券。','Could not confirm a star for the specified repository (not starred or insufficient app access). No coupon was issued.'),
    denied:t('你取消了 GitHub 授权，未进行绑定或发券。','GitHub authorization was canceled; no binding or coupon was completed.'),
    signin:t('请先登录本站，再从活动中心重新发起授权。','Sign in before restarting authorization in the activity center.'),
    invalid:t('此授权链接已失效，请回到活动中心重新开始。','This authorization link is no longer valid. Start again from the activity center.'),
    error:t('本次结果未确认。返回活动中心查看现有绑定和领取状态，再决定是否重试。','This result is unconfirmed. Return to the activity center and check your linked account and reward before retrying.'),
  }
  const good=['bound','claimed','already_claimed'].includes(status)
  return <main className="portal" data-theme={theme==='light'?'feok-light':'feok'}><div className="container"><section className={styles.section+' '+styles.callback} data-testid="activity-github-callback">
    <div className={styles.heading}><span className={styles.symbol}><Github size={22}/></span><div><h2>{t('GitHub 活动授权','GitHub activity authorization')}</h2></div></div>
    <div role={good||status==='loading'?'status':'alert'} className={good?styles.done:styles.notice}>{status==='loading'?<Loader2 size={18} className="animate-spin"/>:good?<Check size={18}/>:<CircleAlert size={18}/>}<span>{results[status]}</span></div>
    <div className={styles.actions}>{status==='signin'?<Link className="btn btn-primary" href="/login?next=%2Factivity">{t('登录','Sign in')}</Link>:<Link className="btn btn-primary" href="/activity">{t('返回活动中心','Back to activities')}</Link>}{['claimed','already_claimed'].includes(status)&&<Link href="/coupons" className="btn btn-outline">{t('查看券包','View wallet')}</Link>}</div>
  </section></div></main>
}
