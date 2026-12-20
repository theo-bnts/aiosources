
ALTER TABLE aiosources.aio_public_access ADD COLUMN seeders_enabled boolean NOT NULL DEFAULT true;
UPDATE aiosources.trusted_users SET permissions = permissions || '{"seeders_enabled":true}'::jsonb
 WHERE NOT (permissions ? 'seeders_enabled');
