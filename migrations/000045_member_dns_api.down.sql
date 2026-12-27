-- The guard and DROP must be one atomic statement, including in autocommit clients.
DO $$ BEGIN
  LOCK TABLE member_dns_keys IN ACCESS EXCLUSIVE MODE;
  IF EXISTS (SELECT 1 FROM member_dns_keys WHERE revoked_at IS NULL AND expires_at > NOW())
  THEN RAISE EXCEPTION 'Revoke active personal DNS keys before rolling back 000045'; END IF;
  DROP TABLE member_dns_keys;
END $$;
