import { expect, type Locator } from '@playwright/test'

// Check the resolved CSS so a theme variable cannot silently replace a palette color.
const colors = {
  blue: 'rgb(147, 197, 253)',
  lavender: 'rgb(196, 181, 253)',
  mint: 'rgb(125, 211, 192)',
  peach: 'rgb(242, 191, 160)',
  pink: 'rgb(240, 179, 200)',
  neutral: 'rgb(136, 144, 156)',
} as const

export async function expectBarColors(bar: Locator, ...order: (keyof typeof colors)[]) {
  const segments = bar.locator('[data-slot="chart-segment"]')
  await expect(segments).toHaveCount(order.length)
  expect(
    await segments.evaluateAll((items) =>
      items.map((item) => getComputedStyle(item).backgroundColor),
    ),
  ).toEqual(order.map((key) => colors[key]))
}
