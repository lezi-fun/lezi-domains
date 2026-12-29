DO $$ BEGIN
 LOCK TABLE external_domains,external_domain_removals IN ACCESS EXCLUSIVE MODE;
 IF EXISTS(SELECT 1 FROM external_domains WHERE state='deleting') OR EXISTS(SELECT 1 FROM external_domain_removals)
 THEN RAISE EXCEPTION 'External domain removal data exists: reconcile and preserve receipts before rollback'; END IF;
 DROP TABLE external_domain_removals;
 ALTER TABLE external_domains DROP CONSTRAINT external_domains_state_check,
  DROP COLUMN removal_nameservers, DROP COLUMN removal_revision, DROP COLUMN removal_started_at,
  ADD CONSTRAINT external_domains_state_check CHECK(state IN ('preparing','ready'));
END $$;
