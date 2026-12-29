// The generic Next rewrite clones request bodies into memory and truncates
// them at 10 MiB. Stream this ONE route instead. No user-controlled target,
// cookies, forwarded headers, redirects, buffering, or plugin execution here.
export const runtime = 'nodejs'
export const dynamic = 'force-dynamic'
const maxWire = 32 * 1024 * 1024 + 65536
const target = new URL('/api/admin/wasm-plugins', process.env.FEOK_UPLOAD_API_ORIGIN)
let uploads = 0
const fail = (status: number, error: string, code?: string) => Response.json({error,code}, {status,headers:{'Cache-Control':'private, no-store'}})

async function route(req: Request) {
  const upload = req.method === 'POST'
  const authorization = req.headers.get('Authorization') || ''
  if (!authorization.startsWith('Bearer ')) return fail(401, '请先以管理员身份登录')
  const headers = new Headers({Authorization: authorization, Accept: 'application/json'})
  let body: ReadableStream<Uint8Array> | undefined
  let exceeded = false
  const stop = new AbortController()
  const signal = AbortSignal.any([req.signal, stop.signal, AbortSignal.timeout(130000)])
  if (upload) {
    const media = req.headers.get('Content-Type') || ''
    if (!/^multipart\/form-data\s*;/i.test(media) || !req.body || req.headers.has('Content-Encoding')) return fail(415, '需要 multipart 插件文件')
    const length = req.headers.get('Content-Length')
    if (length !== null && (!/^\d+$/.test(length) || Number(length) > maxWire)) return fail(413, '插件上传超过 32 MiB 上限')
    if (uploads >= 2) return fail(503, '插件上传正忙，请稍后再试','plugin_upload_busy')
    uploads++
    headers.set('Content-Type', media)
    let size = 0
    body = req.body.pipeThrough(new TransformStream<Uint8Array, Uint8Array>({
      transform(chunk, ctl) {
        size += chunk.byteLength
        if (size > maxWire) { exceeded = true; ctl.error(new Error('limit')); stop.abort(); return }
        ctl.enqueue(chunk)
      },
    }))
  }
  try {
    const response = await fetch(target, {method:req.method, headers, body, duplex:'half', signal, cache:'no-store', redirect:'error'} as RequestInit & {duplex:'half'})
    const responseHeaders = new Headers({'Content-Type':'application/json', 'Cache-Control':'private, no-store'})
    const retry = response.headers.get('Retry-After')
    if (retry) responseHeaders.set('Retry-After', retry)
    return new Response(response.body,{status:response.status,headers:responseHeaders})
  } catch {
    if (exceeded) return fail(413, '插件上传超过 32 MiB 上限')
    return fail(signal.aborted ? 504 : 502, '未能确认插件服务响应，请刷新列表核对')
  } finally {
    if (upload) uploads--
  }
}
export const GET = route
export const POST = route
