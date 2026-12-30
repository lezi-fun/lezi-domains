ALTER TABLE external_domains DROP COLUMN IF EXISTS delegation_observed;
ALTER TABLE external_domains DROP COLUMN IF EXISTS delegation_expected;
ALTER TABLE external_domains DROP COLUMN IF EXISTS delegation_reason;
ALTER TABLE external_domains DROP COLUMN IF EXISTS delegation_state;
ALTER TABLE external_domains DROP COLUMN IF EXISTS delegation_checked_at;
