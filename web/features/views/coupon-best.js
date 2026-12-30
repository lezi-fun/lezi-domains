// Best coupon combination for checkout, mirroring the server pricing in
// internal/handler/coupon_wallet.go: percentage coupons apply first, then
// fixed amounts, each group in ascending coupon ID order, amounts in minor
// units (1/100 energy), percentage discount rounded half up, at most 12
// coupons per order, and every selected coupon must add some discount.
// Exclusive coupons compete as singletons; stackable coupons (for example
// the daily check-in rewards) may combine with each other.
export const MAX_SELECTED_COUPONS = 12

const minorOf = c => Math.round(Number(c.discount_value) * 100)
const expiryOf = c => {
  const t = Date.parse(c.valid_until)
  return Number.isFinite(t) ? t : Number.MAX_SAFE_INTEGER
}

// Evaluate one candidate set exactly like the server. Returns null when any
// coupon would add no discount (the server rejects such a selection).
export function evaluateCombo(coupons, baseMinor) {
  const ordered = [...coupons].sort((a, b) =>
    (a.discount_type === 'percentage' ? 0 : 1) - (b.discount_type === 'percentage' ? 0 : 1) || a.id - b.id)
  let remaining = baseMinor
  for (const c of ordered) {
    const v = minorOf(c)
    let d = c.discount_type === 'percentage' ? Math.floor((remaining * v + 5000) / 10000) : v
    if (d > remaining) d = remaining
    if (d <= 0) return null
    remaining -= d
  }
  return remaining
}

function candidate(coupons, baseMinor) {
  if (!coupons.length || coupons.length > MAX_SELECTED_COUPONS) return null
  const finalMinor = evaluateCombo(coupons, baseMinor)
  if (finalMinor === null) return null
  return {
    ids: coupons.map(c => c.id).sort((a, b) => a - b),
    finalMinor,
    discountMinor: baseMinor - finalMinor,
    // Standalone face value, used only to avoid wasting a big coupon when a
    // smaller combination already reaches the same final price.
    faceMinor: coupons.reduce((sum, c) =>
      sum + (c.discount_type === 'percentage' ? Math.floor((baseMinor * minorOf(c) + 5000) / 10000) : minorOf(c)), 0),
    expiries: coupons.map(expiryOf).sort((a, b) => a - b),
  }
}

// Lower is better: cheapest final price, then least face value spent, then
// soonest-expiring coupons first, then fewer coupons.
function compare(a, b) {
  if (a.finalMinor !== b.finalMinor) return a.finalMinor - b.finalMinor
  if (a.faceMinor !== b.faceMinor) return a.faceMinor - b.faceMinor
  for (let i = 0; i < Math.min(a.expiries.length, b.expiries.length); i++) {
    if (a.expiries[i] !== b.expiries[i]) return a.expiries[i] - b.expiries[i]
  }
  if (a.ids.length !== b.ids.length) return a.ids.length - b.ids.length
  for (let i = 0; i < a.ids.length; i++) if (a.ids[i] !== b.ids[i]) return a.ids[i] - b.ids[i]
  return 0
}

// coupons: eligible wallet rows only (available and valid for this order).
// basePrice: order base price in energy. Returns {ids, finalMinor,
// discountMinor} or null when nothing usable exists.
export function bestCouponCombo(coupons, basePrice) {
  const baseMinor = Math.round(Number(basePrice) * 100)
  if (!Number.isFinite(baseMinor) || baseMinor <= 0) return null
  const usable = (coupons || []).filter(c =>
    c && c.discount_type !== 'quota_increase' && Number(c.discount_value) > 0)
  let best = null
  const consider = set => {
    const c = candidate(set, baseMinor)
    if (c && (!best || compare(c, best) < 0)) best = c
  }
  for (const c of usable) if (!c.rules?.stackable) consider([c])
  const stackable = usable.filter(c => c.rules?.stackable)
  if (stackable.length <= 20) {
    // Exact search; 2^20 subsets is still fast and keeps tie-breaking honest.
    for (let mask = 1; mask < (1 << stackable.length); mask++) {
      const set = []
      for (let i = 0; i < stackable.length; i++) if (mask & (1 << i)) set.push(stackable[i])
      consider(set)
    }
  } else {
    // More stackable coupons than the 12-coupon cap: percentage coupons
    // multiply and fixed coupons add, so for each split of the 12 slots the
    // strongest percentages plus the largest fixed amounts are optimal.
    // Prefer sooner expiry among equals.
    const byValue = (a, b) => minorOf(b) - minorOf(a) || expiryOf(a) - expiryOf(b) || a.id - b.id
    const pct = stackable.filter(c => c.discount_type === 'percentage').sort(byValue)
    const fixed = stackable.filter(c => c.discount_type !== 'percentage').sort(byValue)
    for (let k = 0; k <= MAX_SELECTED_COUPONS; k++) {
      consider([...pct.slice(0, k), ...fixed.slice(0, MAX_SELECTED_COUPONS - k)])
    }
    // Reaching zero with fewer, sooner-expiring coupons beats spending the
    // largest ones: try prefixes ordered by expiry.
    const byExpiry = [...stackable].sort((a, b) => expiryOf(a) - expiryOf(b) || byValue(a, b))
    for (let n = 1; n <= MAX_SELECTED_COUPONS; n++) consider(byExpiry.slice(0, n))
  }
  return best && { ids: best.ids, finalMinor: best.finalMinor, discountMinor: best.discountMinor }
}
