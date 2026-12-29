-- A committed intent survives timeouts/disconnects between PowerDNS and SQL.
ALTER TABLE external_domains DROP CONSTRAINT external_domains_state_check;
ALTER TABLE external_domains ADD COLUMN removal_nameservers TEXT NOT NULL DEFAULT '',
 ADD COLUMN removal_revision VARCHAR(64) NOT NULL DEFAULT '',
 ADD COLUMN removal_started_at TIMESTAMPTZ,
 ADD CONSTRAINT external_domains_state_check CHECK (
  (state IN ('preparing','ready') AND removal_nameservers='' AND removal_revision='' AND removal_started_at IS NULL)
  OR (state='deleting' AND removal_nameservers<>'' AND length(removal_revision)=64 AND removal_started_at IS NOT NULL)
 );
CREATE TABLE external_domain_removals (
 domain_id BIGINT PRIMARY KEY,
 user_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 name VARCHAR(253) NOT NULL,
 completed_at TIMESTAMPTZ NOT NULL
);
