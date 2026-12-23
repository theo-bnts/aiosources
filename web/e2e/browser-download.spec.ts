import { createServer } from 'node:http'
import { test, expect } from '@playwright/test'
import { prepareBrowserDownload } from '../src/lib/browser-download'
import { listen, closeListener } from './server'

test('attachment downloads retain authentication, omit referrers and keep the application open', async ({
  page,
}) => {
  const deliveries: {
    authenticated: boolean
    referrer: string | undefined
    secFetchSite: string | undefined
  }[] = []
  const endpoints: Record<string, string> = {
    private: '/api/catalog-downloads/synthetic-ticket',
    public: '/api/public/catalog-downloads/synthetic-ticket',
    database: '/api/settings/storage/database/export/synthetic-ticket',
    refused: '/api/settings/storage/database/export/refused-ticket',
  }
  const server = createServer((request, response) => {
    if (request.url === '/') {
      response.setHeader(
        'Set-Cookie',
        'download_session=synthetic; HttpOnly; SameSite=Strict; Path=/',
      )
      response.writeHead(200, { 'Content-Type': 'text/html; charset=utf-8' }).end(`
        <!doctype html><title>Attachment test</title>
        <button id="private">Download file</button><button id="public">Download public file</button><button id="database">Export database</button><button id="refused">Export refused</button><p role="alert"></p>
        <script>
          const prepare = (${prepareBrowserDownload.toString()});
          for (const button of document.querySelectorAll('button')) button.onclick = async () => {
            const response = await fetch('/prepare/' + button.id);
            prepare().start(await response.text(), () => {
              document.querySelector('[role=alert]').textContent += 'refused ';
            });
          };
        </script>`)
    } else if (request.url?.startsWith('/prepare/')) {
      const target = endpoints[request.url.slice('/prepare/'.length)]
      if (!target) {
        response.writeHead(404).end()
        return
      }
      response.writeHead(200, { 'Content-Type': 'text/plain' }).end(target)
    } else if (request.url === endpoints.refused) {
      response
        .writeHead(409, { 'Content-Type': 'application/json', 'X-Frame-Options': 'DENY' })
        .end('{"message":"Synthetic refusal"}')
    } else if (request.url && Object.values(endpoints).includes(request.url)) {
      const authenticated = request.headers.cookie === 'download_session=synthetic'
      const secFetchSite =
        typeof request.headers['sec-fetch-site'] === 'string'
          ? request.headers['sec-fetch-site']
          : undefined
      deliveries.push({ authenticated, referrer: request.headers.referer, secFetchSite })
      if (!authenticated) {
        response.writeHead(401).end()
        return
      }
      const filename = request.url.startsWith('/api/settings/storage/database/export/')
        ? 'aiosources-backup-synthetic.dump'
        : 'example.txt'
      response
        .writeHead(200, {
          'Content-Type': 'application/octet-stream',
          'Content-Disposition': `attachment; filename="${filename}"`,
          'Content-Security-Policy':
            "default-src 'none'; frame-ancestors 'self'; base-uri 'none'; form-action 'none'",
          'X-Frame-Options': 'SAMEORIGIN',
        })
        .end('Synthetic attachment')
    } else response.writeHead(404).end()
  })
  const port = await listen(server)
  const origin = `http://127.0.0.1:${port}`
  try {
    await page.goto(origin)
    for (const [id, expectedName] of [
      ['private', 'example.txt'],
      ['public', 'example.txt'],
      ['database', 'aiosources-backup-synthetic.dump'],
    ] as const) {
      const result = page.waitForEvent('download')
      await page.locator(`#${id}`).click()
      const download = await result
      expect(download.suggestedFilename()).toBe(expectedName)
      expect(await download.failure()).toBeNull()
      expect(page.context().pages()).toHaveLength(1)
      await expect(page).toHaveURL(origin + '/')
    }
    // Only the refused download loads a page in its frame.
    await expect(page.getByRole('alert')).toHaveText('')
    await page.locator('#refused').click()
    await expect(page.getByRole('alert')).toHaveText('refused')
    await expect(page.locator('iframe')).toHaveCount(3)
    expect(deliveries).toEqual([
      { authenticated: true, referrer: undefined, secFetchSite: 'same-origin' },
      { authenticated: true, referrer: undefined, secFetchSite: 'same-origin' },
      { authenticated: true, referrer: undefined, secFetchSite: 'same-origin' },
    ])
  } finally {
    await closeListener(server)
  }
})
