'use client'
import { useEffect, useState } from 'react'
import { api } from '@/lib/api'

export type DelegationHealth = {
  state: 'healthy'|'needs_attention'|'unknown'|'checking'
  reason?: string
  expected_nameservers?: string[]
  observed_nameservers?: string[]
  checked_at?: string
  next_check_at: string
}

export const canonicalNS = (ns: string[]) => [...new Set(ns.map(n=>n.toLowerCase().replace(/\.$/,'')))].sort().join('|')

export function useHostedDelegation(zoneId: number, nameservers: string[]) {
  const key=canonicalNS(nameservers)
  const [result,setResult]=useState<{key:string;value:DelegationHealth}>()
  const [requesting,setRequesting]=useState(false)
  useEffect(()=>{
    setResult(undefined)
    setRequesting(false)
    if(!key)return
    let timer:number|undefined,controller:AbortController|undefined,disposed=false,retry=30000,due=0
    function clear(){if(timer!==undefined){window.clearTimeout(timer);timer=undefined}}
    function schedule(delay:number){
      clear();due=Date.now()+delay
      if(document.visibilityState==='visible')timer=window.setTimeout(poll,delay)
    }
    async function poll(){
      clear()
      if(disposed||document.visibilityState!=='visible'||controller)return
      const active=new AbortController();controller=active;setRequesting(true)
      try {
        const value=await api<DelegationHealth>(`/external-domains/${zoneId}/delegation-health`,{authenticated:true,signal:active.signal})
        if(disposed||active.signal.aborted)return
        const validNS=(x:unknown)=>x===undefined||Array.isArray(x)&&x.every(item=>typeof item==='string')
        if(!value||!['healthy','needs_attention','unknown','checking'].includes(value.state)||!Number.isFinite(Date.parse(value.next_check_at))||
          !validNS(value.expected_nameservers)||!validNS(value.observed_nameservers))throw Error('Unconfirmed delegation status')
        if(value.state==='healthy'&&(canonicalNS(value.expected_nameservers||[])!==key||!value.checked_at||!Number.isFinite(Date.parse(value.checked_at))))throw Error('Zone changed')
        setResult({key,value});retry=30000
        schedule(Math.max(15000,Math.min(600000,Date.parse(value.next_check_at)-Date.now())))
      }catch{
        if(disposed||active.signal.aborted)return
        setResult({key,value:{state:'unknown',reason:'network',next_check_at:new Date(Date.now()+retry).toISOString()}})
        schedule(retry);retry=Math.min(retry*2,300000)
      }finally{if(controller===active)controller=undefined;if(!disposed&&!active.signal.aborted)setRequesting(false)}
    }
    function visibility(){
      if(document.visibilityState==='hidden'){
        clear();controller?.abort();controller=undefined;setRequesting(false)
      }else if(!controller){
        if(Date.now()>=due)void poll()
        else schedule(due-Date.now())
      }
    }
    document.addEventListener('visibilitychange',visibility)
    void poll()
    return()=>{disposed=true;clear();controller?.abort();document.removeEventListener('visibilitychange',visibility)}
  },[zoneId,key])
  const current=result?.key===key?result.value:undefined
  // A past success is not current proof after expiry or a change in the
  // configured authoritative NS set. Be honest while a refresh is pending.
  const healthy=current?.state==='healthy'&&Date.parse(current.next_check_at)>Date.now()&&canonicalNS(current.expected_nameservers||[])===key
  return {health:current,healthy,requesting}
}
