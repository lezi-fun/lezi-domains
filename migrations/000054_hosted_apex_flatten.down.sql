-- An older server cannot distinguish managed addresses from manual records.
DO $$ BEGIN
  IF EXISTS(SELECT 1 FROM external_domains WHERE apex_flatten <> '' OR apex_flatten_due IS NOT NULL) THEN
    RAISE EXCEPTION 'Remove hosted apex aliases and confirm authority before rollback';
  END IF;
END $$;
DROP INDEX external_domains_apex_flatten_due;
ALTER TABLE external_domains DROP COLUMN apex_flatten_due, DROP COLUMN apex_flatten;
