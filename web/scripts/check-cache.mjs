// Run against a production build. No session, token or third-party OAuth request is needed.
import assert from 'node:assert/strict'

const origin = new URL(process.argv[2] || 'http://127.0.0.1:3001').origin
const paths = [
  '/login', '/auth/callback', '/dashboard', '/domains', '/pending-domains',
  '/orders', '/checkout', '/payment/success', '/payment/failure', '/profile',
  '/plugins', '/coupons', '/invitations', '/admin', '/admin/domains', '/admin/partner-api', '/admin/plugins',
]

const assets = new Set()
let deploymentId

for (const path of paths) {
  for (const rsc of [false, true]) {
    const label = path + (rsc ? ' (RSC)' : ' (HTML)')
    const response = await fetch(origin + path + (rsc ? '?_rsc' : ''), {
      headers: rsc ? { RSC: '1' } : { Accept: 'text/html' },
      redirect: 'manual',
      signal: AbortSignal.timeout(10000),
    })
    assert.equal(response.status, 200, label)
    const type = response.headers.get('content-type')?.split(';')[0]
    assert.equal(type, rsc ? 'text/x-component' : 'text/html', label)
    const policy = response.headers.get('cache-control') || ''
    assert.match(policy, /\bno-store\b/i, label + ' returned ' + policy)
    assert.doesNotMatch(policy, /\bs-maxage=[1-9]/i, label + ' returned ' + policy)
    assert.equal(response.headers.get('cdn-cache-control'), 'no-store', label)
    if (rsc) {
      await response.body?.cancel()
      assert.equal(response.headers.get('x-nextjs-deployment-id'), deploymentId, label)
    } else {
      const html = await response.text()
      const version = html.match(/<html[^>]* data-dpl-id="([^"]+)"/)?.[1]
      assert.ok(version, label + ' is missing the deployment ID')
      deploymentId ??= version
      assert.equal(version, deploymentId, label)
      const references = [...html.matchAll(/(?:href|src)="(\/_next\/static\/[^"]+\.(?:css|js)\?[^"]+)"/g)]
      assert.ok(references.length > 0, label + ' is missing the styles and scripts')
      for (const [, reference] of references) {
        const asset = new URL(reference.replaceAll('&amp;', '&'), origin)
        assert.equal(asset.searchParams.get('dpl'), deploymentId, asset.pathname)
        assets.add(asset.href)
      }
    }
    if (path === '/auth/callback') {
      assert.equal(response.headers.get('referrer-policy'), 'no-referrer', label)
    }
  }
}

for (const url of assets) {
  const response = await fetch(url, { signal: AbortSignal.timeout(10000) })
  await response.body?.cancel()
  assert.equal(response.status, 200, url)
  const css = new URL(url).pathname.endsWith('.css')
  assert.match(response.headers.get('content-type') || '', css ? /^text\/css\b/i : /\bjavascript\b/i, url)
  assert.match(response.headers.get('cache-control') || '', /\bimmutable\b/i, url)
}

console.log(`Verified HTML and RSC on ${paths.length} routes and ${assets.size} versioned CSS/JS assets at ${origin}`)
