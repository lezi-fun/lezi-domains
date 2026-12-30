-- Older versions cannot enforce the new registration and revision boundaries.
-- Never silently drop clients or let managed tokens become legacy tokens.
DO $$ BEGIN
  IF EXISTS (SELECT 1 FROM oauth_provider_applications)
     OR EXISTS (SELECT 1 FROM oauth_provider_codes WHERE client_revision <> 0)
     OR EXISTS (SELECT 1 FROM oauth_provider_tokens WHERE client_revision <> 0) THEN
    RAISE EXCEPTION 'OAuth applications or managed grants exist: preserve or explicitly retire them before rollback';
  END IF;
END $$;
ALTER TABLE oauth_provider_tokens DROP COLUMN client_revision;
ALTER TABLE oauth_provider_codes DROP COLUMN client_revision;
DROP TABLE oauth_provider_applications;
