'use client'

import { confirmDialog } from '@/features/confirm'

import { observer } from 'mobx-react-lite'
import { useBox, useMount, useToast } from '@/features/hooks'
import axios from '../utils/axios'
import { formatDateTime } from '../utils/time'
import { Plus, Trash2, Copy } from 'lucide-react'
import PageHeader from '../components/ui/PageHeader'
import EmptyState from '../components/ui/EmptyState'
import YLoader from '../components/brand/YLoader'

// 方向 B 合作方 API 管理：partnerId=lezidomains，专用服务账号 key 生成/撤销。
export default observer(function AdminPartnerApi() {
  const toast = useToast()
  const loading = useBox(true)
  const status = useBox(null)
  const newKey = useBox('')
  const keyName = useBox('')
  const busy = useBox(false)

  const fetchStatus = async () => {
    loading.value = true
    try {
      const { data } = await axios.get('/api/admin/partner-api')
      status.value = data
    } catch (error) {
      toast.error(error.response?.data?.error || '获取合作方 API 状态失败')
    } finally {
      loading.value = false
    }
  }

  const createKey = async () => {
    busy.value = true
    try {
      const { data } = await axios.post('/api/admin/partner-api/keys', { name: keyName.value.trim() })
      newKey.value = data.key
      keyName.value = ''
      toast.success('key 已生成，只显示这一次')
      await fetchStatus()
    } catch (error) {
      toast.error(error.response?.data?.error || '生成 key 失败')
    } finally {
      busy.value = false
    }
  }

  const revokeKey = async (key) => {
    if (!await confirmDialog(`撤销 key ${key.key_prefix}？立即生效，合作方将无法调用。`)) return
    busy.value = true
    try {
      await axios.delete(`/api/admin/partner-api/keys/${key.id}`)
      toast.success('已撤销')
      await fetchStatus()
    } catch (error) {
      toast.error(error.response?.data?.error || '撤销失败')
    } finally {
      busy.value = false
    }
  }

  const toggleEnabled = async () => {
    busy.value = true
    try {
      await axios.put('/api/admin/partner-api', { enabled: !status.value.enabled })
      await fetchStatus()
    } catch (error) {
      toast.error(error.response?.data?.error || '保存失败')
    } finally {
      busy.value = false
    }
  }

  const copyKey = async () => {
    try {
      await navigator.clipboard.writeText(newKey.value)
      toast.success('已复制')
    } catch {
      toast.error('复制失败，请手动选中复制')
    }
  }

  useMount(fetchStatus)

  const s = status.value
  return (
    <div className="y-page">
      <PageHeader
        eyebrow="合作方接入"
        title="合作方 API"
        description="方向 B：合作方服务端以专用服务账号 key 调用本站 /api/partner/v1/* 注册域名、改 NS。partnerId：lezidomains。"
      />
      {loading.value && !s ? (
        <YLoader />
      ) : (
        <>
          <section className="y-panel">
            <div className="y-panel-header">
              <div>
                <h2 className="m-0 text-base font-semibold text-y-text">接入状态</h2>
                <p className="m-0 mt-0.5 text-sm text-y-muted">
                  接口地址：https://feok.uk/api/partner/v1 · 总开关{s?.enabled ? '已开启' : '已关闭'}
                  {s?.service_account
                    ? ` · 服务账号 ${s.service_account.username}，配额 ${s.service_account.used}/${s.service_account.quota}`
                    : ' · 服务账号尚未创建（生成第一把 key 时自动创建）'}
                </p>
              </div>
              <button type="button" className="btn btn-ghost btn-sm" disabled={busy.value} onClick={toggleEnabled}>
                {s?.enabled ? '关闭接口' : '开启接口'}
              </button>
            </div>
            <div className="flex flex-col gap-4 p-5">
              <div className="flex flex-wrap items-end gap-3">
                <label className="y-field min-w-0 flex-1">
                  <span className="y-field-label">新 key 备注名</span>
                  <input
                    type="text"
                    value={keyName.value}
                    onChange={(e) => (keyName.value = e.target.value)}
                    placeholder="如 zerexa-prod"
                    autoComplete="off"
                    className="input input-bordered w-full"
                  />
                </label>
                <button type="button" className="btn btn-primary gap-1.5" disabled={busy.value} onClick={createKey}>
                  <Plus size={16} strokeWidth={1.5} /> 生成 key
                </button>
              </div>
              {newKey.value && (
                <div className="y-inset flex flex-col gap-2 p-4">
                  <p className="m-0 text-sm font-semibold text-y-text">
                    明文 key 只显示这一次，请立即通过安全渠道交给合作方：
                  </p>
                  <div className="flex flex-wrap items-center gap-2">
                    <code className="min-w-0 flex-1 break-all text-sm">{newKey.value}</code>
                    <button type="button" className="btn btn-ghost btn-sm gap-1.5" onClick={copyKey}>
                      <Copy size={14} /> 复制
                    </button>
                    <button type="button" className="btn btn-ghost btn-sm" onClick={() => (newKey.value = '')}>
                      已保存，隐藏
                    </button>
                  </div>
                </div>
              )}
            </div>
          </section>

          <section className="y-panel">
            <div className="y-panel-header">
              <div>
                <h2 className="m-0 text-base font-semibold text-y-text">API key</h2>
                <p className="m-0 mt-0.5 text-sm text-y-muted">库里只存哈希；撤销立即生效。最多同时 10 把有效 key。</p>
              </div>
            </div>
            {!s?.keys?.length ? (
              <EmptyState title="还没有 key" description="生成第一把 key 后合作方接口自动开启。" />
            ) : (
              <table data-responsive="rows" className="y-table">
                <thead>
                  <tr>
                    <th>前缀</th>
                    <th>备注名</th>
                    <th>创建时间</th>
                    <th>最近使用</th>
                    <th>状态</th>
                    <th />
                  </tr>
                </thead>
                <tbody>
                  {s.keys.map((key) => (
                    <tr key={key.id}>
                      <td><code>{key.key_prefix}</code></td>
                      <td>{key.name || '—'}</td>
                      <td>{formatDateTime(key.created_at)}</td>
                      <td>{key.last_used_at ? formatDateTime(key.last_used_at) : '从未'}</td>
                      <td>{key.revoked_at ? `已撤销 ${formatDateTime(key.revoked_at)}` : '有效'}</td>
                      <td>
                        {!key.revoked_at && (
                          <button
                            type="button"
                            className="btn btn-ghost btn-sm gap-1.5"
                            disabled={busy.value}
                            onClick={() => revokeKey(key)}
                          >
                            <Trash2 size={14} /> 撤销
                          </button>
                        )}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            )}
          </section>
        </>
      )}
    </div>
  )
})
