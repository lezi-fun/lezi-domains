-- Downgrade only a never-used wallet. Restoring the old application would
-- otherwise lose claims, campaign restrictions or reserved order discounts.
DO $$ BEGIN
 IF EXISTS (SELECT 1 FROM order_coupon_lines) OR EXISTS (SELECT 1 FROM coupons WHERE rules IS NOT NULL)
 OR EXISTS (SELECT 1 FROM coupon_claims w WHERE NOT EXISTS (SELECT 1 FROM coupon_usage u WHERE u.coupon_id=w.coupon_id AND u.user_id=w.user_id))
 THEN RAISE EXCEPTION 'coupon wallet has business data; restore a consistent pre-migration backup instead'; END IF;
END $$;
ALTER TABLE payments DROP COLUMN wallet_checkout_url,DROP COLUMN wallet_review;
DROP TABLE order_coupon_lines, coupon_claims;
ALTER TABLE orders DROP COLUMN wallet_checkout, DROP COLUMN wallet_request_key, DROP COLUMN wallet_request_hash;
ALTER TABLE coupons DROP COLUMN rules;
