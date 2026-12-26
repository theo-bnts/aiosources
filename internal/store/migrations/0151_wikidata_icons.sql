-- Wikidata items lend their Wikimedia Commons image by product name.
ALTER TABLE aiosources.sw_sync_state
 ADD COLUMN wikidata_icons_indexed BIGINT NOT NULL DEFAULT 0,
 ADD COLUMN wikidata_icons_synced_at TIMESTAMPTZ,
 DROP CONSTRAINT sw_sync_state_phase_check,
 ADD CONSTRAINT sw_sync_state_phase_check
 CHECK(phase IN ('idle','nvd_meta','nvd_dump','nvd_incremental','winget','homebrew','icons','winget_icons','caskflow_icons','wikidata_icons','merging','projecting','cleanup','recovery'));

ALTER TABLE aiosources.sw_icons
 ADD COLUMN name TEXT NOT NULL DEFAULT '',
 ADD COLUMN aliases TEXT[] NOT NULL DEFAULT '{}',
 DROP CONSTRAINT sw_icons_provider_check,
 ADD CONSTRAINT sw_icons_provider_check CHECK(provider IN ('winget','caskflow','wikidata')),
 DROP CONSTRAINT sw_icons_icon_ref_check,
 ADD CONSTRAINT sw_icons_icon_ref_check CHECK(
  icon_ref='' OR
  icon_ref ~ '^winget:[0-9a-f]{64}\.(ico|png|jpe?g)$' OR
  (icon_ref ~ '^caskflow:[a-z0-9][a-z0-9@+._-]{0,127}$' AND position('..' in icon_ref)=0) OR
  (icon_ref ~ '^wikidata:[0-9a-f]/[0-9a-f]{2}/[^/?#[:space:]]+/250px-[^/?#[:space:]]+$' AND position('..' in icon_ref)=0)
 );

ALTER TABLE aiosources.sw_catalog
 DROP CONSTRAINT sw_catalog_icon_ref_check,
 ADD CONSTRAINT sw_catalog_icon_ref_check CHECK(
  icon_ref='' OR
  icon_ref ~ '^winget:[0-9a-f]{64}\.(ico|png|jpe?g)$' OR
  (icon_ref ~ '^caskflow:[a-z0-9][a-z0-9@+._-]{0,127}$' AND position('..' in icon_ref)=0) OR
  (icon_ref ~ '^wikidata:[0-9a-f]/[0-9a-f]{2}/[^/?#[:space:]]+/250px-[^/?#[:space:]]+$' AND position('..' in icon_ref)=0)
 );
