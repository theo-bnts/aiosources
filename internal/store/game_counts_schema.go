package store

// Count each IGDB entry once, including entries without a type. The remainder
// belongs to Other. This expression also forms part of migration 121.
const gameKindTotals = `
 SELECT COALESCE(sum(delta),0) AS works,
 COALESCE(sum(delta) FILTER(WHERE kind='main game'),0) AS main_games,
 COALESCE(sum(delta) FILTER(WHERE kind IN ('dlc','dlc addon','dlc/add-on','dlc add-on')),0) AS dlc,
 COALESCE(sum(delta) FILTER(WHERE kind IN ('expansion','standalone expansion')),0) AS expansions
 FROM kinds`

// Read existing game types once on upgrade. Subsequent changes are applied in
// the same transactions as publication, pruning and reset.
const gameCountsSchema = `
ALTER TABLE aiosources.igdb_state
 ADD COLUMN main_games BIGINT NOT NULL DEFAULT 0,
 ADD COLUMN dlc BIGINT NOT NULL DEFAULT 0,
 ADD COLUMN expansions BIGINT NOT NULL DEFAULT 0;
WITH kinds AS (
 SELECT lower(trim(game_data->>'kind')) AS kind, 1 AS delta
 FROM aiosources.aio_works WHERE media_type='game' AND igdb_id<>''
), counts AS (` + gameKindTotals + `)
UPDATE aiosources.igdb_state SET works=counts.works,main_games=counts.main_games,
 dlc=counts.dlc,expansions=counts.expansions FROM counts WHERE singleton;
`
