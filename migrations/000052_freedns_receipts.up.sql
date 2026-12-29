-- FreeDNS has no order idempotency parameter or per-end-user owner field.
-- Keep an independently committed dispatch/ownership fence after fulfillment.
CREATE TABLE IF NOT EXISTS freedns_receipts (
 provider VARCHAR(64) NOT NULL, domain VARCHAR(253) NOT NULL, uid BIGINT NOT NULL,
 digest VARCHAR(64) NOT NULL, intent VARCHAR(64) NOT NULL, phase VARCHAR(16) NOT NULL,
 remote_id BIGINT NOT NULL DEFAULT 0, remote_created VARCHAR(64) NOT NULL DEFAULT '',
 snapshot_cipher TEXT NOT NULL, ns_plan TEXT NOT NULL, provisioned BOOLEAN NOT NULL DEFAULT false, PRIMARY KEY (provider,domain)
);
