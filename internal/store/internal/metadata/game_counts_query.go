package metadata

// Count each IGDB entry once, including entries without a type. The remainder
// belongs to Other. Keep migration 121 independent of subsequent query changes.
const gameKindTotals = `
 SELECT COALESCE(sum(delta),0) AS works,
 COALESCE(sum(delta) FILTER(WHERE kind='main game'),0) AS main_games,
 COALESCE(sum(delta) FILTER(WHERE kind IN ('dlc','dlc addon','dlc/add-on','dlc add-on')),0) AS dlc,
 COALESCE(sum(delta) FILTER(WHERE kind IN ('expansion','standalone expansion')),0) AS expansions
 FROM kinds`
