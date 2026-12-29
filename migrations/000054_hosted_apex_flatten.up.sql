-- The intent, before/after journal and scheduler live in the same externally
-- verified owner row as other authoritative operations. Never adopt DNS data
-- just because it matches a guessed target.
ALTER TABLE external_domains ADD COLUMN apex_flatten TEXT NOT NULL DEFAULT '';
ALTER TABLE external_domains ADD COLUMN apex_flatten_due TIMESTAMPTZ;
CREATE INDEX external_domains_apex_flatten_due ON external_domains(apex_flatten_due)
 WHERE state='ready' AND apex_flatten_due IS NOT NULL;
