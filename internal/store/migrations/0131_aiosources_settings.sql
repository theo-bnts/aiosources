-- Keep the complete settings document, including its revision and secret references.
UPDATE aiosources.settings SET key = 'aiosources.config.v2'
 WHERE key = 'aiosource.config.v2';

UPDATE aiosources.activity_logs SET kind = 'aiosources.incident'
 WHERE kind = 'aiosource.incident';
