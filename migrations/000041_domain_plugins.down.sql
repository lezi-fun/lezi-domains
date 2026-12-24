-- An old binary would treat uploaded providers as locally owned DNS zones.
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM domain_plugins WHERE id NOT IN ('zerexa','noxc') OR encrypted_key <> '' OR NOT enabled)
    THEN RAISE EXCEPTION 'Remove custom plugins, restore environment credentials and enable built-ins before rollback';
    END IF;
END $$;
DROP TABLE domain_plugins;
