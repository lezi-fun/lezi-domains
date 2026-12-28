-- One statement even under psql autocommit: reject live zones or active claims
-- while holding all namespace locks. Rolling back SQL never removes a DNS zone.
DO $$ BEGIN
  LOCK TABLE root_domains, external_domains, external_domain_claims IN ACCESS EXCLUSIVE MODE;
  IF EXISTS (SELECT FROM external_domains) THEN
    RAISE EXCEPTION 'Export and retire external zones before rollback';
  END IF;
  IF EXISTS (SELECT FROM external_domain_claims WHERE expires_at > now()) THEN
    RAISE EXCEPTION 'Wait for outstanding external-domain claims to expire before rollback';
  END IF;
  DROP TRIGGER root_domain_guard ON root_domains;
  DROP TRIGGER external_domain_guard ON external_domains;
  DROP FUNCTION feok_external_namespace_guard();
  DROP TABLE external_domain_claims;
  DROP TABLE external_domains;
  DELETE FROM system_settings WHERE setting_key='allow_external_domains';
END $$;
