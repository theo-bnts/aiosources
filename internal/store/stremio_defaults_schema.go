package store

// Seed the instance-wide Stremio cached-results default without altering
// existing manifests or connection overrides.
const stremioDefaultsSchema = `
ALTER TABLE aiosources.runtime_settings DROP CONSTRAINT runtime_settings_section_check;
ALTER TABLE aiosources.runtime_settings ADD CONSTRAINT runtime_settings_section_check
 CHECK(section IN ('debrid','outgoing','connections','stremio','history','identification','matching','metadata','metadata_retries','source_retries','debrid_retries','downloads','security','trusted_security','payloads'));
INSERT INTO aiosources.runtime_settings(section,values)
 VALUES('stremio','{"max_cached":10}'::jsonb)
 ON CONFLICT(section) DO NOTHING;
`
