-- Files written to disk for a config version (JSON array of {path, content});
-- empty for versions that were only loaded into Caddy's memory.
ALTER TABLE config_history ADD COLUMN files TEXT NOT NULL DEFAULT '';
