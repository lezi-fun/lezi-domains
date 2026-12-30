DO $$ BEGIN
 LOCK TABLE activity_github_states, activity_github_settings, activity_github_bindings, activity_github_awards IN ACCESS EXCLUSIVE MODE;
 IF EXISTS (SELECT 1 FROM activity_github_awards)
 OR EXISTS (SELECT 1 FROM activity_github_bindings)
 OR EXISTS (SELECT 1 FROM activity_github_settings WHERE enabled OR secret_cipher<>'' OR revision<>1)
 THEN RAISE EXCEPTION 'GitHub activity has business data; restore a consistent backup instead'; END IF;
 DROP TABLE activity_github_awards, activity_github_bindings, activity_github_states, activity_github_settings;
END $$;
