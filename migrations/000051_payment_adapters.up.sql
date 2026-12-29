-- Merchant versions are immutable. Disabling or rotating affects new attempts only.
CREATE UNIQUE INDEX payment_package_identity ON wasm_plugin_packages(id,digest);
CREATE TABLE adapter_merchants (
 id BIGSERIAL PRIMARY KEY, plugin_id VARCHAR(64) NOT NULL, digest CHAR(64) NOT NULL,
 title VARCHAR(64) NOT NULL, merchant VARCHAR(96) NOT NULL, currency CHAR(3) NOT NULL CHECK(currency IN ('CNY','USD')),
 rate_num BIGINT NOT NULL CHECK(rate_num BETWEEN 1 AND 1000000), rate_den BIGINT NOT NULL CHECK(rate_den BETWEEN 1 AND 1000000),
 encrypted TEXT NOT NULL, enabled BOOLEAN NOT NULL DEFAULT TRUE,
 FOREIGN KEY(plugin_id,digest) REFERENCES wasm_plugin_packages(id,digest) ON UPDATE RESTRICT ON DELETE RESTRICT
);
CREATE UNIQUE INDEX adapter_active_merchant ON adapter_merchants(plugin_id) WHERE enabled;
CREATE TABLE adapter_routes (order_id BIGINT PRIMARY KEY REFERENCES orders(id), method VARCHAR(16) NOT NULL CHECK(method IN ('nodeloc','plugin')));
CREATE TABLE adapter_attempts (
 order_id BIGINT PRIMARY KEY REFERENCES orders(id), method_id BIGINT NOT NULL REFERENCES adapter_merchants(id),
 reference CHAR(32) NOT NULL UNIQUE, frozen CHAR(64) NOT NULL, amount_minor BIGINT NOT NULL CHECK(amount_minor BETWEEN 1 AND 9999999999),
 state VARCHAR(16) NOT NULL CHECK(state IN ('creating','pending','closed','paid','review')),
 transaction_id VARCHAR(128) NOT NULL DEFAULT '', checkout_url TEXT NOT NULL DEFAULT '',
 funds_received BOOLEAN NOT NULL DEFAULT FALSE, last_query_at TIMESTAMPTZ, created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
-- This identity spans secret rotations. An upstream transaction is never credited to two orders.
CREATE TABLE adapter_receipts (identity CHAR(64) PRIMARY KEY, order_id BIGINT NOT NULL UNIQUE REFERENCES adapter_attempts(order_id));
