// One delegated listener set also covers streamed and client-rendered cards.
const surfaces = [
  '.panel', '.y-panel', '.y-tile', '.y-link-tile', '.metric-card',
  '.workspace-start-card', '.oauth-panel', '.hero-visual button', '.search-frame',
].join(',')

export function attachGlassMotion(root: HTMLElement) {
  const quiet = matchMedia('(prefers-reduced-motion: reduce), (prefers-reduced-transparency: reduce), (forced-colors: active)')
  const controller = new AbortController()
  const options = { signal: controller.signal, passive: true }
  let current: HTMLElement | null = null
  let pointer: number | undefined
  let bounds: DOMRect
  let frame = 0
  let x = 0, y = 0

  function reset() {
    if (!current) return
    cancelAnimationFrame(frame)
    frame = 0
    const card = current
    current = null
    pointer = undefined
    delete card.dataset.glass
    // Leave the reflection in place while it fades, even on a quick re-entry.
    setTimeout(() => {
      if (card.hasAttribute('data-glass')) return
      card.style.removeProperty('--glass-x')
      card.style.removeProperty('--glass-y')
    }, 300)
  }

  function paint() {
    frame = 0
    if (!current?.isConnected) return reset()
    current.style.setProperty('--glass-x', x.toFixed(4))
    current.style.setProperty('--glass-y', y.toFixed(4))
  }

  function track(event: PointerEvent) {
    if (quiet.matches || !event.isPrimary || !(event.target instanceof Element)) return
    const touch = event.pointerType === 'touch'
    if (touch && event.type === 'pointermove') return
    if (event.type === 'pointerdown' && event.button !== 0) return
    const card = event.target.closest<HTMLElement>(surfaces)
    if (!card || card.matches(':disabled')) return reset()
    if (card !== current) {
      reset()
      // The hit box stays still while its two glass layers tilt.
      bounds = card.getBoundingClientRect()
      if (!bounds.width || !bounds.height) return
      current = card
    }
    pointer = event.pointerId
    x = Math.max(0, Math.min(1, (event.clientX - bounds.left) / bounds.width))
    y = Math.max(0, Math.min(1, (event.clientY - bounds.top) / bounds.height))
    const state = touch ? 'touch' : (event.buttons & 1) ? 'press' : 'hover'
    if (card.dataset.glass !== state) card.dataset.glass = state
    if (!frame) frame = requestAnimationFrame(paint)
  }

  function release(event: PointerEvent) {
    if (!current || pointer !== event.pointerId) return
    if (event.type === 'pointerup' && event.pointerType !== 'touch' && current.matches(':hover')) {
      current.dataset.glass = 'hover'
    } else reset()
  }

  root.addEventListener('pointermove', track, options)
  root.addEventListener('pointerdown', track, options)
  root.addEventListener('pointerout', event => {
    if (pointer !== event.pointerId) return
    if (!(event.relatedTarget instanceof Node) || !current?.contains(event.relatedTarget)) reset()
  }, options)
  window.addEventListener('pointerup', release, options)
  window.addEventListener('pointercancel', release, options)
  window.addEventListener('blur', reset, options)
  window.addEventListener('resize', reset, options)
  window.addEventListener('scroll', reset, { ...options, capture: true })
  document.addEventListener('visibilitychange', reset, options)
  quiet.addEventListener('change', reset, options)
  return () => {
    controller.abort()
    reset()
  }
}
