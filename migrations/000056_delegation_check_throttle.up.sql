-- Delegation health check throttling: persist the last UI probe result so
-- reopening the page within one month does not re-probe DNS delegation.
ALTER TABLE external_domains ADD COLUMN IF NOT EXISTS delegation_checked_at TIMESTAMPTZ;
ALTER TABLE external_domains ADD COLUMN IF NOT EXISTS delegation_state VARCHAR(32) NOT NULL DEFAULT '';
ALTER TABLE external_domains ADD COLUMN IF NOT EXISTS delegation_reason VARCHAR(64) NOT NULL DEFAULT '';
ALTER TABLE external_domains ADD COLUMN IF NOT EXISTS delegation_expected TEXT NOT NULL DEFAULT '';
ALTER TABLE external_domains ADD COLUMN IF NOT EXISTS delegation_observed TEXT NOT NULL DEFAULT '';
