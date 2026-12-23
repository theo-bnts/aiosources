-- Until 2.7.0 one shared "downloads" route covered every debrid service, and it
-- was only read as a fallback since. Give each service its own copy, so that
-- editing one service no longer resets the others.
UPDATE aiosources.network_settings n SET
 revision = n.revision + 1,
 overrides = CASE WHEN n.overrides ? 'downloads'
  THEN (SELECT jsonb_object_agg(target, n.overrides->'downloads') FROM unnest(services.targets) target) || (n.overrides - 'downloads')
  ELSE n.overrides END,
 role_routing = (SELECT COALESCE(jsonb_object_agg(scope.id, CASE WHEN scope.routes ? 'downloads'
  THEN (SELECT jsonb_object_agg(target, scope.routes->'downloads') FROM unnest(services.targets) target) || (scope.routes - 'downloads')
  ELSE scope.routes END), '{}') FROM jsonb_each(n.role_routing) AS scope(id, routes)),
 user_routing = (SELECT COALESCE(jsonb_object_agg(scope.id, CASE WHEN scope.routes ? 'downloads'
  THEN (SELECT jsonb_object_agg(target, scope.routes->'downloads') FROM unnest(services.targets) target) || (scope.routes - 'downloads')
  ELSE scope.routes END), '{}') FROM jsonb_each(n.user_routing) AS scope(id, routes))
FROM (SELECT ARRAY['download:alldebrid','download:debridlink','download:deepbrid','download:premiumize','download:realdebrid','download:torbox'] AS targets) services
WHERE n.overrides ? 'downloads'
 OR jsonb_path_exists(n.role_routing, '$.*.downloads')
 OR jsonb_path_exists(n.user_routing, '$.*.downloads');
