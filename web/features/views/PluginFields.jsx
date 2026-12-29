'use client'

import { useState } from 'react'
import { ShieldCheck } from 'lucide-react'
import { ChoiceSelect } from '@/components/choice-select'
import { useUi } from '@/components/providers'

export default function PluginFields({ plugin: p, callback, personal }) {
  const { t } = useUi()
  const [auth, setAuth] = useState(p.client_auth || 'basic')
  const driver = p.manifest.driver
  const login = p.kind === 'oauth'
  const pod = driver === 'dnspod-v3'
  function field(key, label, placeholder, type = 'text') {
    const endpoints=p.manifest.backend?.endpoints
    const fixed=endpoints && ({base_url:(endpoints.state||endpoints.api)?.split('/').slice(0,3).join('/'),authorize_url:endpoints.authorize,token_url:endpoints.token,userinfo_url:endpoints.userinfo})[key]
    return <label>{label}<input name={key} type={type} required readOnly={!!fixed} defaultValue={fixed || p[key] || ''}
      autoComplete="off" spellCheck="false" placeholder={placeholder} /></label>
  }
  return <>
    {login && <>
      <div className="plugin-servers"><strong>{t('在服务商登记此回调地址', 'Register this redirect URL')}</strong>
        <code>{callback + p.manifest.id + '/callback'}</code>
      </div>
      {field('client_id', 'Client ID', 'client-id')}
      {field('authorize_url', t('授权地址', 'Authorization URL'), 'https://id.example.org/authorize', 'url')}
      {field('token_url', t('令牌地址', 'Token URL'), 'https://id.example.org/token', 'url')}
      {field('userinfo_url', t('用户信息地址', 'UserInfo URL'), 'https://id.example.org/userinfo', 'url')}
      <label>{t('授权范围', 'Scopes')}<input name="scopes" defaultValue={p.scopes || 'openid profile email'} /></label>
      <div className="y-field">
        <label htmlFor="plugin-auth">{t('客户端认证方式', 'Client authentication')}</label>
        <ChoiceSelect id="plugin-auth" value={auth} onValueChange={setAuth} options={[
          { value: 'basic', label: 'HTTP Basic' }, { value: 'post', label: 'Client secret POST' },
        ]} />
        <input name="client_auth" type="hidden" value={auth} />
      </div>
      <p>{t('服务商需支持 PKCE S256，并返回 sub、email 以及布尔值 email_verified。已有邮箱不会自动合并。', 'Requires PKCE S256, sub, email and a boolean email_verified. Existing accounts are not merged by email.')}</p>
    </>}
    {p.kind === 'delegation' && <>
      <p>{personal ? t('先在服务商添加完整域名。本插件只读取分配给域名的 NS，确认前不会更改委派。', 'Add the full domain first. This connection only reads its assigned nameservers.')
        : t('请先在服务商添加根域名。站点会管理其下的 NS 委派，其他解析记录仍由子区服务器托管。', 'Add the parent zone at the provider first. The site manages NS delegations there. Other records stay on the child server.')}</p>
      <div className="plugin-servers"><strong>{t('所需权限', 'Required access')}</strong>
        <code>{pod ? 'DescribeDomain' + (personal ? '' : ', DescribeRecordList, CreateRecord, DeleteRecord')
          : 'Zone Read' + (personal ? '' : ' + DNS Read / Edit')}</code>
      </div>
      {pod && field('secret_id', 'SecretId', 'AKID…')}
    </>}
    {(p.kind === 'dns' || p.kind === 'registrar' || !p.kind) && field('base_url', t('接口地址', 'API origin'), 'https://api.example.org', 'url')}
    {driver === 'zerexa-v1' && field('partner_id', t('合作方 ID', 'Partner ID'), 'lezidomains')}
    {p.kind === 'dns' && <label>{t('PowerDNS 服务器 ID', 'PowerDNS server ID')}
      <input name="server_id" required defaultValue={p.server_id || 'localhost'} /></label>}
    {['dns', 'nameservers'].includes(p.kind) && <>
      <label>{t('域名服务器', 'Nameservers')}
        <textarea name="nameservers" required rows={4} spellCheck="false" autoCapitalize="none"
          placeholder={'ns1.example.org\nns2.example.org'} defaultValue={p.nameservers?.join('\n')} /></label>
      <p>{t('填写 2 至 8 个主机名，每行一个。', 'Enter 2 to 8 different hostnames, one per line.')}</p>
    </>}
    {p.kind !== 'nameservers' && <>
      <label>{login ? 'Client Secret' : pod ? 'SecretKey' : driver === 'cloudflare-v4' ? 'API Token' : t('API 密钥', 'API key')}
        <input type="password" name={login ? 'client_secret' : 'api_key'} required={!p.configured}
          autoComplete="new-password" maxLength={4096}
          placeholder={p.configured ? t('留空保留当前密钥', 'Leave blank to keep current key') : t('输入服务商提供的密钥', 'Enter your provider key')} />
      </label>
      <p className="plugin-note"><ShieldCheck size={16} />{t('密钥加密保存，修改连接参数需重新填写。', 'Keys are encrypted. Re-enter the key when changing connection settings.')}</p>
    </>}
  </>
}
