package store

// Replace legacy selfh.st software icon references with strictly validated,
// provider-namespaced Microsoft WinGet and CaskFlow icon metadata (zero remote
// image bytes are ever downloaded or stored).
const softwareIconsSchema = `
ALTER TABLE aiosources.sw_sync_state
 ADD COLUMN winget_icons_indexed BIGINT NOT NULL DEFAULT 0,
 ADD COLUMN caskflow_icons_indexed BIGINT NOT NULL DEFAULT 0,
 ADD COLUMN winget_icons_etag TEXT NOT NULL DEFAULT '',
 ADD COLUMN winget_icons_synced_at TIMESTAMPTZ,
 ADD COLUMN caskflow_icons_etag TEXT NOT NULL DEFAULT '',
 ADD COLUMN caskflow_icons_synced_at TIMESTAMPTZ;
ALTER TABLE aiosources.sw_sync_state DROP CONSTRAINT IF EXISTS sw_sync_state_phase_check;
ALTER TABLE aiosources.sw_sync_state ADD CONSTRAINT sw_sync_state_phase_check
 CHECK(phase IN ('idle','nvd_meta','nvd_dump','nvd_incremental','winget','homebrew','icons','winget_icons','caskflow_icons','merging','projecting','cleanup','recovery'));
UPDATE aiosources.sw_sync_state
 SET icons=0,icons_indexed=0,icons_etag='',icons_synced_at=NULL
 WHERE singleton;

DROP TABLE aiosources.sw_icons;
CREATE TABLE aiosources.sw_icons (
 provider TEXT NOT NULL CHECK(provider IN ('winget','caskflow')),
 external_id TEXT NOT NULL,
 icon_ref TEXT NOT NULL DEFAULT '' CHECK(
  icon_ref='' OR
  icon_ref ~ '^winget:[0-9a-f]{64}\.(ico|png|jpe?g)$' OR
  (icon_ref ~ '^caskflow:[a-z0-9][a-z0-9@+._-]{0,127}$' AND position('..' in icon_ref)=0)
 ),
 source_hash TEXT NOT NULL DEFAULT '',
 sw_seen BIGINT NOT NULL DEFAULT 0,
 PRIMARY KEY(provider, external_id)
);
CREATE INDEX sw_icons_provider_seen ON aiosources.sw_icons(provider, sw_seen);

UPDATE aiosources.sw_catalog SET icon_ref='' WHERE icon_ref<>'';
ALTER TABLE aiosources.sw_catalog DROP CONSTRAINT IF EXISTS sw_catalog_icon_ref_check;
ALTER TABLE aiosources.sw_catalog ADD CONSTRAINT sw_catalog_icon_ref_check CHECK(
 icon_ref='' OR
 icon_ref ~ '^winget:[0-9a-f]{64}\.(ico|png|jpe?g)$' OR
 (icon_ref ~ '^caskflow:[a-z0-9][a-z0-9@+._-]{0,127}$' AND position('..' in icon_ref)=0)
);

UPDATE aiosources.aio_works
 SET poster_path='',
     software_data=software_data - 'icon_ref' - 'has_icon'
 WHERE media_type='software'
  AND (poster_path<>'' OR software_data ? 'icon_ref' OR software_data ? 'has_icon');
`
