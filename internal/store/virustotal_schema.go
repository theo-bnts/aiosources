package store

// Add per-audience and per-trusted-user outgoing routing columns alongside
// VirusTotal file-scanning configuration, persistent quota tracking, and
// verdict caching.
const virustotalAndScopedRoutingSchema = `
ALTER TABLE aiosources.network_settings
 ADD COLUMN role_routing jsonb NOT NULL DEFAULT '{}'::jsonb,
 ADD COLUMN user_routing jsonb NOT NULL DEFAULT '{}'::jsonb;
ALTER TABLE aiosources.network_settings
 ADD CONSTRAINT network_settings_role_routing_check CHECK (jsonb_typeof(role_routing) = 'object'),
 ADD CONSTRAINT network_settings_user_routing_check CHECK (jsonb_typeof(user_routing) = 'object');

CREATE TABLE aiosources.virustotal_settings (
 singleton boolean NOT NULL DEFAULT true PRIMARY KEY CHECK (singleton),
 revision bigint NOT NULL DEFAULT 1 CHECK (revision > 0),
 enabled boolean NOT NULL DEFAULT false,
 api_key_secret text NOT NULL DEFAULT '',
 max_file_mib integer NOT NULL DEFAULT 650 CHECK (max_file_mib BETWEEN 1 AND 650),
 requests_per_minute integer NOT NULL DEFAULT 4 CHECK (requests_per_minute BETWEEN 1 AND 10000),
 daily_limit integer NOT NULL DEFAULT 500 CHECK (daily_limit BETWEEN 0 AND 10000000),
 monthly_limit integer NOT NULL DEFAULT 15500 CHECK (monthly_limit BETWEEN 0 AND 100000000),
 cache_hours integer NOT NULL DEFAULT 168 CHECK (cache_hours BETWEEN 0 AND 720),
 allow_admin boolean NOT NULL DEFAULT true,
 allow_trusted boolean NOT NULL DEFAULT false,
 allow_public boolean NOT NULL DEFAULT false,
 user_overrides jsonb NOT NULL DEFAULT '{}'::jsonb CHECK (jsonb_typeof(user_overrides) = 'object'),
 categories jsonb NOT NULL DEFAULT '[]'::jsonb CHECK (jsonb_typeof(categories) = 'array')
);
INSERT INTO aiosources.virustotal_settings(singleton) VALUES(true) ON CONFLICT(singleton) DO NOTHING;

CREATE TABLE aiosources.virustotal_quota_usage (
 period_kind text NOT NULL CHECK (period_kind IN ('day', 'month')),
 period_key text NOT NULL,
 used integer NOT NULL DEFAULT 0 CHECK (used >= 0),
 updated_at timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY (period_kind, period_key)
);

CREATE TABLE aiosources.virustotal_quota_state (
 singleton boolean NOT NULL DEFAULT true PRIMARY KEY CHECK (singleton),
 cooldown_until timestamptz,
 cooldown_reason text NOT NULL DEFAULT '',
 updated_at timestamptz NOT NULL DEFAULT now()
);
INSERT INTO aiosources.virustotal_quota_state(singleton) VALUES(true) ON CONFLICT(singleton) DO NOTHING;

CREATE TABLE aiosources.virustotal_scan_cache (
 sha256 text NOT NULL PRIMARY KEY CHECK (sha256 ~ '^[0-9a-f]{64}$'),
 release_key text NOT NULL DEFAULT '',
 filename text NOT NULL DEFAULT '',
 file_size bigint NOT NULL DEFAULT 0 CHECK (file_size >= 0),
 verdict text NOT NULL CHECK (verdict IN ('clean', 'suspicious', 'malicious', 'inconclusive')),
 stats jsonb NOT NULL CHECK (jsonb_typeof(stats) = 'object'),
 scanned_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX virustotal_scan_cache_release_key_idx
 ON aiosources.virustotal_scan_cache(release_key, scanned_at DESC)
 WHERE release_key <> '';
CREATE INDEX virustotal_scan_cache_scanned_at_idx
 ON aiosources.virustotal_scan_cache(scanned_at DESC);
`
