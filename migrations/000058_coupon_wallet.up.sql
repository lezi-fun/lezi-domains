ALTER TABLE coupons ADD COLUMN IF NOT EXISTS rules TEXT;
ALTER TABLE orders ADD COLUMN IF NOT EXISTS wallet_checkout BOOLEAN NOT NULL DEFAULT false;
ALTER TABLE orders ADD COLUMN IF NOT EXISTS wallet_request_key VARCHAR(64) NOT NULL DEFAULT '', ADD COLUMN IF NOT EXISTS wallet_request_hash VARCHAR(64) NOT NULL DEFAULT '';
CREATE UNIQUE INDEX coupon_order_request ON orders(user_id,wallet_request_key) WHERE wallet_request_key<>'';
ALTER TABLE payments ADD COLUMN IF NOT EXISTS wallet_checkout_url TEXT NOT NULL DEFAULT '', ADD COLUMN IF NOT EXISTS wallet_review BOOLEAN NOT NULL DEFAULT false;
CREATE TABLE coupon_claims (
  user_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  coupon_id BIGINT NOT NULL REFERENCES coupons(id) ON DELETE RESTRICT,
  claimed_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  PRIMARY KEY(user_id,coupon_id)
);
CREATE INDEX coupon_claims_campaign ON coupon_claims(coupon_id);
CREATE TABLE order_coupon_lines (
  order_id BIGINT NOT NULL REFERENCES orders(id) ON DELETE RESTRICT,
  coupon_id BIGINT NOT NULL REFERENCES coupons(id) ON DELETE RESTRICT,
  user_id BIGINT NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
  code VARCHAR(50) NOT NULL,
  discount_minor BIGINT NOT NULL CHECK(discount_minor > 0),
  state VARCHAR(10) NOT NULL CHECK(state IN ('reserved','used','released')),
  PRIMARY KEY(order_id,coupon_id)
);
CREATE INDEX order_coupon_capacity ON order_coupon_lines(coupon_id,state,user_id);
-- Prior use establishes ownership, not a second credit. Never mutate historical prices.
INSERT INTO coupon_claims(user_id,coupon_id,claimed_at)
SELECT user_id,coupon_id,min(used_at) FROM coupon_usage GROUP BY user_id,coupon_id
ON CONFLICT DO NOTHING;
-- Existing pending discounted orders keep their original amount and identifiers;
-- account for their one future use before accepting new reservations.
INSERT INTO coupon_claims(user_id,coupon_id,claimed_at)
 SELECT user_id,coupon_id,min(created_at) FROM orders WHERE status='pending' AND coupon_id IS NOT NULL AND discount_amount>0 GROUP BY user_id,coupon_id
 ON CONFLICT DO NOTHING;
INSERT INTO order_coupon_lines(order_id,coupon_id,user_id,code,discount_minor,state)
 SELECT o.id,c.id,o.user_id,c.code,(o.discount_amount*100)::bigint,'reserved'
 FROM orders o JOIN coupons c ON c.id=o.coupon_id WHERE o.status='pending' AND o.discount_amount>0;
-- Older deployments can have a terminal order with money still in flight.
-- Do not make that coupon available merely because the old order was timed out.
-- A confirmed negative keeps no hold, but still needs the terminal-callback guard.
INSERT INTO order_coupon_lines(order_id,coupon_id,user_id,code,discount_minor,state)
 SELECT o.id,c.id,o.user_id,c.code,(o.discount_amount*100)::bigint,
 CASE WHEN o.status='refunded' THEN 'released'
      WHEN EXISTS(SELECT 1 FROM payments p WHERE p.order_id=o.id AND p.status NOT IN ('failed','refunded'))
        OR EXISTS(SELECT 1 FROM adapter_attempts a WHERE a.order_id=o.id AND (a.state<>'closed' OR a.funds_received))
        OR (EXISTS(SELECT 1 FROM adapter_routes r WHERE r.order_id=o.id)
            AND NOT EXISTS(SELECT 1 FROM adapter_attempts a WHERE a.order_id=o.id)
            AND NOT EXISTS(SELECT 1 FROM payments p WHERE p.order_id=o.id))
      THEN 'reserved' ELSE 'released' END
 FROM orders o JOIN coupons c ON c.id=o.coupon_id
 WHERE o.status IN ('cancelled','expired','refunded') AND o.discount_amount>0
 AND (EXISTS(SELECT 1 FROM payments p WHERE p.order_id=o.id)
      OR EXISTS(SELECT 1 FROM adapter_routes r WHERE r.order_id=o.id));
INSERT INTO coupon_claims(user_id,coupon_id,claimed_at)
 SELECT l.user_id,l.coupon_id,min(o.created_at) FROM order_coupon_lines l JOIN orders o ON o.id=l.order_id
 GROUP BY l.user_id,l.coupon_id ON CONFLICT DO NOTHING;
UPDATE orders o SET wallet_checkout=true WHERE EXISTS(SELECT 1 FROM order_coupon_lines l WHERE l.order_id=o.id);
