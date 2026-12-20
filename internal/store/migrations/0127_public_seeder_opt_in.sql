
ALTER TABLE aiosources.aio_public_access ALTER COLUMN seeders_enabled SET DEFAULT false;
UPDATE aiosources.aio_public_access SET seeders_enabled=false WHERE singleton AND seeders_enabled;
