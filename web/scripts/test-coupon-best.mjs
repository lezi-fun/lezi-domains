import assert from 'node:assert/strict'
import { bestCouponCombo, evaluateCombo } from '../features/views/coupon-best.js'

const fixed = (id, amount, stackable = true, valid_until) =>
  ({ id, discount_type: 'fixed', discount_value: amount, rules: { stackable }, valid_until })
const pct = (id, percent, stackable = true, valid_until) =>
  ({ id, discount_type: 'percentage', discount_value: percent, rules: { stackable }, valid_until })

// Server order: percentage first, then fixed. 100 -> 80 -> 75.
assert.equal(evaluateCombo([fixed(2, 5), pct(1, 20)], 10000), 7500)
// A coupon adding no discount invalidates the set, like the server.
assert.equal(evaluateCombo([fixed(1, 100), fixed(2, 1)], 10000), null)
assert.equal(evaluateCombo([fixed(1, 60), fixed(2, 60)], 10000), 0)

// Daily check-in coupons stack: twelve 1-energy coupons beat one exclusive 10.
const daily = Array.from({ length: 15 }, (_, i) => fixed(100 + i, 1))
let best = bestCouponCombo([...daily, fixed(1, 10, false)], 50)
assert.equal(best.ids.length, 12)
assert.equal(best.discountMinor, 1200)
assert.equal(best.finalMinor, 3800)

// Exclusive coupon wins when it is worth more than the stackable pile.
best = bestCouponCombo([fixed(1, 50, false), fixed(2, 1), fixed(3, 1)], 50)
assert.deepEqual(best.ids, [1])
assert.equal(best.finalMinor, 0)

// Percentage plus fixed stackable beats either alone.
best = bestCouponCombo([pct(1, 20), fixed(2, 5), fixed(3, 24, false)], 100)
assert.deepEqual(best.ids, [1, 2])
assert.equal(best.finalMinor, 7500)

// Zero reached with fewer coupons: do not waste the extra ones.
best = bestCouponCombo([fixed(1, 30), fixed(2, 30), fixed(3, 30)], 50)
assert.equal(best.finalMinor, 0)
assert.equal(best.ids.length, 2)

// Same final price: sooner-expiring coupon is spent first.
best = bestCouponCombo([
  fixed(1, 50, false, '2027-06-01T00:00:00Z'),
  fixed(2, 50, false, '2027-01-01T00:00:00Z'),
], 50)
assert.deepEqual(best.ids, [2])

// Large wallet (>20 stackable): cap of 12, strongest combination chosen.
const many = [
  ...Array.from({ length: 25 }, (_, i) => fixed(200 + i, 1)),
  pct(300, 50), fixed(301, 40),
]
best = bestCouponCombo(many, 100)
assert.equal(best.ids.length, 12)
assert.ok(best.ids.includes(300) && best.ids.includes(301))
assert.equal(best.finalMinor, 0)

// Nothing usable.
assert.equal(bestCouponCombo([], 50), null)
assert.equal(bestCouponCombo([fixed(1, 1)], 0), null)
assert.equal(bestCouponCombo([{ id: 1, discount_type: 'quota_increase', discount_value: 1 }], 50), null)

console.log('PASS coupon best combo: stacking, exclusive, cap 12, expiry, zero-waste')
