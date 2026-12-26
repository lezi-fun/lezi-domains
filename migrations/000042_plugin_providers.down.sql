DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM root_domains WHERE dns_plugin_id <> '' OR parent_plugin_id <> '')
       OR EXISTS (SELECT 1 FROM user_plugin_configs)
       OR EXISTS (SELECT 1 FROM domain_plugins WHERE options <> ''
                  OR (manifest <> '' AND NULLIF(manifest, '')::jsonb->>'driver' NOT IN ('zerexa-v1','noxc-v2'))) THEN
        RAISE EXCEPTION 'Remove DNS bindings and new provider plugins before rolling back';
    END IF;
END $$;
ALTER TABLE root_domains DROP COLUMN dns_plugin_id;
ALTER TABLE domain_plugins DROP COLUMN options;
DROP TABLE user_plugin_configs;
ALTER TABLE root_domains DROP COLUMN parent_plugin_id;
ALTER TABLE domain_plugins DROP COLUMN user_enabled;
