import type { Locator } from '@playwright/test'
import { test, expect, createStremioAccess } from './fixtures'

async function simulateChromeTranslate(scope: Locator) {
  await scope.evaluate((root) => {
    const walker = document.createTreeWalker(root, NodeFilter.SHOW_TEXT)
    const nodes: Text[] = []
    let current = walker.nextNode()
    while (current) {
      const parent = current.parentElement
      const tag = parent?.tagName.toLowerCase()
      if (
        current instanceof Text &&
        current.nodeValue?.trim() &&
        tag &&
        !['script', 'style', 'svg', 'option', 'textarea'].includes(tag) &&
        !parent?.closest('svg')
      ) {
        nodes.push(current)
      }
      current = walker.nextNode()
    }
    for (const node of nodes) {
      const outer = document.createElement('font')
      outer.style.verticalAlign = 'inherit'
      const inner = document.createElement('font')
      inner.style.verticalAlign = 'inherit'
      node.parentNode?.replaceChild(outer, node)
      outer.appendChild(inner)
      inner.appendChild(node)
      node.nodeValue = `[FR] ${node.nodeValue}`
    }
  })
}

test('SecretPicker Add and Replace survive Chrome Auto-Translate DOM wrapping with stable button width', async ({
  page,
}) => {
  const errors: string[] = []
  page.on('pageerror', (error) => errors.push(error.message))

  await page.goto('/remotes/settings')
  await page.getByRole('button', { name: 'Add remote catalog', exact: true }).first().click()
  const remoteDialog = page.getByRole('dialog', { name: /Add remote catalog$/ })
  await expect(remoteDialog).toBeVisible()
  await expect(remoteDialog).toHaveAccessibleName('Add remote catalog')

  await simulateChromeTranslate(remoteDialog)
  await expect(remoteDialog).toHaveAccessibleName('[FR] Add remote catalog')
  await remoteDialog.getByRole('button', { name: /Add sharing password/ }).click()

  const createSecretDialog = page.getByRole('dialog', { name: /Add sharing password/ })
  await expect(createSecretDialog).toBeVisible()
  await expect(page.getByRole('heading', { name: 'Unable to open this page' })).toHaveCount(0)

  let releasePut!: () => void
  const putGate = new Promise<void>((resolve) => {
    releasePut = resolve
  })
  await page.route('**/api/secrets/*', async (route) => {
    if (route.request().method() === 'PUT') await putGate
    await route.fallback()
  })

  await simulateChromeTranslate(createSecretDialog)
  await createSecretDialog
    .getByLabel('[FR] Sharing password', { exact: true })
    .fill('synthetic-translated-secret')
  const storeButton = createSecretDialog.getByRole('button', { name: /Store and select/ })
  // Wait for the dialog's opening zoom to finish before measuring its contents.
  await createSecretDialog.evaluate(async (dialog) => {
    await Promise.all(dialog.getAnimations().map((animation) => animation.finished))
  })
  const storeWidthBefore = (await storeButton.boundingBox())!.width
  await storeButton.click()
  await expect(storeButton).toHaveAttribute('aria-busy', 'true')
  await expect(storeButton.locator('svg')).toHaveCount(2)
  expect(Math.abs((await storeButton.boundingBox())!.width - storeWidthBefore)).toBeLessThanOrEqual(
    1,
  )
  releasePut()
  await expect(createSecretDialog).toBeHidden()
  await page.unroute('**/api/secrets/*')

  let releaseGet!: () => void
  const getGate = new Promise<void>((resolve) => {
    releaseGet = resolve
  })
  await page.route('**/api/secrets', async (route) => {
    if (route.request().method() === 'GET') await getGate
    await route.fallback()
  })

  await simulateChromeTranslate(remoteDialog)
  const replaceButton = remoteDialog.getByRole('button', { name: /Replace sharing password/ })
  const replaceWidthBefore = (await replaceButton.boundingBox())!.width
  await replaceButton.click()
  await expect(replaceButton).toHaveAttribute('aria-busy', 'true')
  await expect(replaceButton.locator('svg').last()).toBeVisible()
  expect(
    Math.abs((await replaceButton.boundingBox())!.width - replaceWidthBefore),
  ).toBeLessThanOrEqual(1)
  releaseGet()

  const replaceDialog = page.getByRole('dialog', { name: /Replace sharing password/ })
  await expect(replaceDialog).toBeVisible()
  await page.unroute('**/api/secrets')
  await expect(page.getByRole('heading', { name: 'Unable to open this page' })).toHaveCount(0)
  expect(errors).toEqual([])
})

test('CopyButton icon swap survives Chrome Auto-Translate DOM wrapping', async ({ page }) => {
  const errors: string[] = []
  page.on('pageerror', (error) => errors.push(error.message))

  await createStremioAccess(page)
  await page.goto('/addon/settings')
  await page.getByRole('button', { name: 'Replace installation key', exact: true }).click()
  const confirm = page.getByRole('alertdialog')
  await confirm.getByRole('button', { name: 'Replace installation key', exact: true }).click()

  const credentialDialog = page.getByRole('dialog')
  await expect(credentialDialog).toBeVisible()
  await simulateChromeTranslate(credentialDialog)

  const copyButton = credentialDialog.getByRole('button', {
    name: 'Copy manifest URL',
    exact: true,
  })
  await copyButton.click()
  await expect(credentialDialog.getByRole('status')).toContainText('Copied to your clipboard.')
  await expect(page.getByRole('heading', { name: 'Unable to open this page' })).toHaveCount(0)
  expect(errors).toEqual([])
})
