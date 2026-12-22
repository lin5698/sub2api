import { expect, test } from '@playwright/test'

for (const view of ['admin', 'user']) {
  test(`${view} usage distributions follow their card width and keep all columns visible`, async ({ page }) => {
    await page.setViewportSize({ width: 1440, height: 950 })
    await page.goto('/e2e/harness/distributions.html?' + view)
    const card = page.locator('main > .card').filter({ hasText: '分组使用分布' })
    const table = card.locator('table').first()
    await expect(table.locator('thead th')).toHaveCount(view === 'admin' ? 6 : 5)
    await page.evaluate(() => document.fonts.ready)
    for (const classic of [true, false]) {
      await page.locator('html').evaluate((el, enabled) => el.classList.toggle('classic', enabled), classic)
      // The same viewport can leave very different widths for the cards.
      for (const width of [1176, 1440, 704]) {
        await page.locator('main').evaluate((el, px) => { el.style.width = px + 'px' }, width)
        const dimensions = await card.evaluate(el => {
          const graph = el.querySelector('canvas')!.parentElement!.getBoundingClientRect()
          const list = el.querySelector('table')!.parentElement!
          const bounds = list.getBoundingClientRect()
          return {
            stacked: bounds.top >= graph.bottom,
            emptyBelow: el.getBoundingClientRect().bottom - Math.max(graph.bottom, bounds.bottom),
            overflow: list.scrollWidth - list.clientWidth,
          }
        })
        expect(dimensions, `main width ${width}, classic ${classic}`).toMatchObject({ stacked: width < 1440, overflow: 0 })
        expect(dimensions.emptyBelow, `main width ${width}, classic ${classic}`).toBeLessThan(24)
      }
    }
    // Match the narrow, two-column usage page with the group list scrolled.
    await page.locator('main').evaluate(el => { el.style.width = '1176px' })
    const scroller = table.locator('..')
    for (const fraction of [0.5, 1]) {
      const gap = await scroller.evaluate((list, position) => {
        list.scrollTop = position * (list.scrollHeight - list.clientHeight)
        const box = list.closest('.distribution-card')!.getBoundingClientRect()
        return { top: list.scrollTop, bottom: box.bottom - list.getBoundingClientRect().bottom }
      }, fraction)
      expect(gap.top).toBeGreaterThan(0)
      expect(gap.bottom).toBeGreaterThanOrEqual(0)
      expect(gap.bottom).toBeLessThan(24)
    }
    await scroller.evaluate(list => { list.scrollTop = 0 })
    await page.setViewportSize({ width: 390, height: 844 })
    await page.locator('main').evaluate(el => el.style.removeProperty('width'))
    await card.getByRole('button', { name: '按实际消费' }).click()
    const first = table.locator('tbody tr').first()
    await expect(first).toContainText('分组-14-长名称')
    const names = await table.locator('thead th').allTextContents()
    expect(await first.locator('td[data-label]').evaluateAll(cells =>
      cells.map(cell => getComputedStyle(cell, '::before').content.replaceAll('"', ''))
    )).toEqual(names.slice(1))
    expect(await card.evaluate(el => el.scrollWidth - el.clientWidth)).toBe(0)
    if (view === 'admin') {
      await page.route('**/admin/dashboard/user-breakdown?*', route => route.fulfill({
        json: { code: 0, data: { users: [{ user_id: 1, email: 'user@example.org', requests: 1,
          total_tokens: 20, actual_cost: 1, account_cost: 2, cost: 3 }] } }
      }))
      const expand = first.getByRole('button')
      await expand.press('Enter')
      await expect(expand).toHaveAttribute('aria-expanded', 'true')
      await expect(card.getByText('user@example.org')).toBeVisible()
      await expand.click()
      await expect(expand).toHaveAttribute('aria-expanded', 'false')
    }
  })
}

test('one group next to many models uses the space above its last row', async ({ page }) => {
  await page.setViewportSize({ width: 1176, height: 800 })
  await page.goto('/e2e/harness/distributions.html?admin&single')
  const card = page.locator('main > .card').filter({ hasText: '分组使用分布' })
  const row = card.locator('tbody tr')
  await expect(row).toHaveCount(1)
  const bottomGap = await card.evaluate(el =>
    el.getBoundingClientRect().bottom - el.querySelector('tbody tr')!.getBoundingClientRect().bottom
  )
  expect(bottomGap).toBeLessThan(24)
})
