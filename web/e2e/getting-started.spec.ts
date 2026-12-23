import pg from 'pg'
import { test, expect } from './fixtures'

test('getting started finishes after identification even when no safe match exists', async ({
  page,
  server,
}) => {
  const session = await (await page.request.get('/api/session')).json()
  const headers = { 'X-CSRF-Token': session.csrf_token, Origin: server.origin }
  const current = await (await page.request.get('/api/aiosources')).json()
  expect(
    (
      await page.request.put('/api/aiosources/config', {
        headers,
        data: { ...current.config, auto_sync: false, auto_match: false },
      })
    ).status(),
  ).toBe(204)
  expect(
    (
      await page.request.put('/api/providers/ux-source', {
        headers,
        data: {
          revision: '',
          json: JSON.stringify({
            version: 1,
            id: 'ux-source',
            name: 'Example source',
            adapter: 'http_json',
            enabled: true,
            url: server.sourceURL,
          }),
        },
      })
    ).status(),
  ).toBe(200)
  const db = new pg.Client({ connectionString: server.databaseURL })
  await db.connect()
  try {
    await db.query(`INSERT INTO aiosources.aio_works(media_type,tmdb_id,imdb_id,years)
      VALUES('movie','101','tt7654321','{2021}');
      INSERT INTO aiosources.aio_titles(work_id,title,normalized)
      SELECT id,'Unrelated Film','unrelated film' FROM aiosources.aio_works;
      INSERT INTO aiosources.torrents(provider_id,source_id,fields)
      VALUES('ux-source','one','{"title":"Unknown release 2020","info_hash":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}')`)
  } finally {
    await db.end()
  }
  expect((await page.request.post('/api/aiosources/match', { headers })).status()).toBe(204)
  await expect
    .poll(async () => {
      const data = await (await page.request.get('/api/aiosources')).json()
      return !data.matching && data.status.matching_pending === 0 && data.status.unmatched === 1
    })
    .toBe(true)
  await page.goto('/addon/settings')
  await expect(page.getByRole('heading', { name: 'Stremio', exact: true })).toBeVisible()
  await expect(page.getByRole('region', { name: 'Getting started', exact: true })).toHaveCount(0)
  await expect(page.getByRole('button', { name: 'Create access', exact: true })).toBeVisible()
  expect((await (await page.request.get('/api/aiosources')).json()).config.torbox_secret).toBe('')
})
