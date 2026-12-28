-- User-verified external zones are never registrar products. Account deletion
-- must not silently orphan a live authoritative DNS zone.
CREATE TABLE external_domains (
  id BIGSERIAL PRIMARY KEY, user_id BIGINT NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
  name VARCHAR(253) NOT NULL UNIQUE CHECK (name = lower(rtrim(name,'.')) AND length(name) > 0), state VARCHAR(16) NOT NULL CHECK(state IN ('preparing','ready')),
  marker VARCHAR(80) NOT NULL, import_plan TEXT NOT NULL DEFAULT '',
  created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(), updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX external_domains_owner ON external_domains(user_id);
CREATE TABLE external_domain_claims (
  id BIGSERIAL PRIMARY KEY, user_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  name VARCHAR(253) NOT NULL, token VARCHAR(80) NOT NULL, expires_at TIMESTAMPTZ NOT NULL,
  next_check TIMESTAMPTZ NOT NULL, next_confirm TIMESTAMPTZ NOT NULL, preview TEXT NOT NULL DEFAULT '', preview_until TIMESTAMPTZ NOT NULL,
  created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(), UNIQUE(user_id,name)
);
-- Serialize namespace reservations with platform root creation (including
-- direct DB writes); suffix matches require a dot boundary, never LIKE.
CREATE FUNCTION feok_external_namespace_guard() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE n TEXT;
BEGIN
  PERFORM pg_advisory_xact_lock(130602441);
  IF TG_TABLE_NAME = 'external_domains' THEN
    n := lower(rtrim(NEW.name,'.'));
    IF EXISTS(SELECT FROM root_domains WHERE n = lower(rtrim(domain,'.'))
      OR right(n,length(rtrim(domain,'.'))+1)='.'||lower(rtrim(domain,'.'))
      OR right(lower(rtrim(domain,'.')),length(n)+1)='.'||n)
      OR EXISTS(SELECT FROM external_domains WHERE id<>NEW.id AND
        (name=n OR right(name,length(n)+1)='.'||n OR right(n,length(name)+1)='.'||name))
    THEN RAISE EXCEPTION 'DNS namespace already reserved' USING ERRCODE='23505'; END IF;
  ELSE
    n := lower(rtrim(NEW.domain,'.'));
    IF EXISTS(SELECT FROM external_domains WHERE name=n OR right(name,length(n)+1)='.'||n
      OR right(n,length(name)+1)='.'||name) THEN
      RAISE EXCEPTION 'DNS namespace already reserved' USING ERRCODE='23505';
    END IF;
  END IF;
  RETURN NEW;
END $$;
CREATE TRIGGER external_domain_guard BEFORE INSERT OR UPDATE OF name ON external_domains
FOR EACH ROW EXECUTE FUNCTION feok_external_namespace_guard();
CREATE TRIGGER root_domain_guard BEFORE INSERT OR UPDATE OF domain ON root_domains
FOR EACH ROW EXECUTE FUNCTION feok_external_namespace_guard();
INSERT INTO system_settings(setting_key,setting_value,description,created_at,updated_at)
VALUES ('allow_external_domains','false','Allow verified external DNS zone onboarding',NOW(),NOW())
ON CONFLICT (setting_key) DO NOTHING;
