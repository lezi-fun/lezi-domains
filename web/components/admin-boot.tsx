// The admin shell must have a usable recovery screen even when Next's own
// CSS and runtime are unavailable. This code is delivered in the document.
const recoveryCss = `
.feok-boot { display: none; }
html[data-feok-admin-boot] .site-layout {
  visibility: var(--feok-shell-visibility, hidden);
}
html[data-feok-admin-boot="waiting"] .feok-boot { display: var(--feok-boot-display, grid); }
html[data-feok-admin-boot="failed"] .site-layout { visibility: hidden; }
html[data-feok-admin-boot="failed"] .feok-boot { display: grid; }
.feok-boot {
  position: fixed; inset: 0; z-index: 80; place-items: center; padding: 24px;
  background: var(--bg, #080b14); color: var(--ink, #e8eefb); font: 400 16px/1.6 system-ui, sans-serif;
}
.feok-boot-card {
  width: 100%; max-width: 420px; box-sizing: border-box; padding: 26px;
  border: 1px solid var(--line, #22304a); border-radius: 16px; background: var(--surface, #0e1423);
}
.feok-boot-card strong { font-size: 18px; }
.feok-boot-card p { margin: 8px 0 0; }
.feok-boot-card button {
  margin-top: 18px; min-height: 44px; padding: 0 16px; border: 0; border-radius: 10px;
  background: var(--button, #83b5ff); color: var(--on-button, #071b39); font: inherit;
}
.feok-boot-error, html[data-feok-admin-boot="failed"] .feok-boot-wait { display: none; }
html[data-feok-admin-boot="failed"] .feok-boot-error { display: block; }
`

const bootScript = `
(function () {
  if (!/^\\/admin(?:\\/|$)/.test(location.pathname)) return;
  var root = document.documentElement;
  var marker = '_feok_retry';
  var hydrated = false;
  var retrying = false;
  var initial = new URL(location.href);
  root.dataset.feokAdminBoot = 'waiting';

  function retry() {
    var next = new URL(location.href);
    next.searchParams.set(marker, Date.now().toString(36));
    location.replace(next.href);
  }

  function styled() {
    return getComputedStyle(root).getPropertyValue('--feok-boot-display').trim() === 'none';
  }

  function showFailure() {
    root.dataset.feokAdminBoot = 'failed';
  }

  function resourceFailed() {
    if (retrying) return;
    if (initial.searchParams.has(marker)) showFailure();
    else {
      retrying = true;
      retry();
    }
  }

  function assetError(event) {
    var node = event.target;
    if (!(node instanceof HTMLScriptElement) && !(node instanceof HTMLLinkElement && node.rel === 'stylesheet')) return;
    var url = new URL(node.src || node.href, location.href);
    if (url.origin === location.origin && url.pathname.indexOf('/_next/static/') === 0) resourceFailed();
  }

  function ready() {
    if (retrying || !hydrated || !styled()) return;
    clearTimeout(deadline);
    window.removeEventListener('error', assetError, true);
    window.removeEventListener('feok:hydrated', appReady);
    document.removeEventListener('click', handleRetry);
    delete root.dataset.feokAdminBoot;
    var clean = new URL(location.href);
    if (clean.searchParams.has(marker)) {
      clean.searchParams.delete(marker);
      history.replaceState(history.state, '', clean.href);
    }
  }

  function appReady() {
    hydrated = true;
    ready();
  }

  function handleRetry(event) {
    if (event.target instanceof Element && event.target.closest('[data-feok-retry]')) retry();
  }

  var deadline = setTimeout(showFailure, 12000);
  window.addEventListener('error', assetError, true);
  window.addEventListener('feok:hydrated', appReady);
  document.addEventListener('click', handleRetry);
  window.addEventListener('load', function () {
    if (!styled()) resourceFailed();
    else ready();
  }, { once: true });
})();
`

export function AdminBootHead() {
  return <>
    <style dangerouslySetInnerHTML={{ __html: recoveryCss }} />
    <script dangerouslySetInnerHTML={{ __html: bootScript }} />
  </>
}

export function AdminBootStatus() {
  return <div className="feok-boot">
    <div className="feok-boot-card">
      <div className="feok-boot-wait" role="status">正在加载管理后台…</div>
      <div className="feok-boot-error" role="alert">
        <strong>管理后台暂时无法加载</strong>
        <p>页面资源没能完整加载，请重试。</p>
        <button type="button" data-feok-retry>重新加载</button>
      </div>
    </div>
  </div>
}
