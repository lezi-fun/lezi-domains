'use client'

import { useLayoutEffect, useRef } from 'react'

// Reserve the illustration in the responsive grid; never mount a second scene.
// Coordinates are document-relative, so the sky scrolls naturally with the hero
// without a scroll listener, per-frame layout reads or a viewport-width override.
export function HomeSkyAnchor() {
  const anchor = useRef<HTMLSpanElement>(null)
  useLayoutEffect(() => {
    const marker = anchor.current
    const sky = document.getElementById('feok-sky')
    const camera = sky?.querySelector<HTMLElement>('.solar-camera')
    if (!marker || !sky || !camera) return
    function sync() {
      if (!marker?.isConnected || !sky || !camera?.offsetWidth) return
      const rect = marker.getBoundingClientRect()
      const origin = sky.getBoundingClientRect()
      // A fallback page arrival may still be translating the hero. Its temporary
      // displacement is not part of the target camera position.
      const arrival = marker.closest('.page-arrival')
      const shift = arrival && getComputedStyle(arrival).translate
      const [dx = 0, dy = 0] = shift && shift !== 'none' ? shift.split(' ').map(parseFloat) : []
      const base = parseFloat(getComputedStyle(camera).width)
      sky.style.setProperty('--home-x', (rect.left + rect.width / 2 - origin.left - dx) + 'px')
      sky.style.setProperty('--home-y', (rect.top - origin.top - dy) + 'px')
      sky.style.setProperty('--home-scale', String(rect.width / base))
    }
    sync()
    const observer = new ResizeObserver(sync)
    for (const element of [marker, marker.parentElement, marker.closest('.hero-grid'), marker.closest('.site-content'), camera]) {
      if (element) observer.observe(element)
    }
    return () => observer.disconnect()
  }, [])
  return <span ref={anchor} className="home-solar-anchor" aria-hidden="true" />
}
