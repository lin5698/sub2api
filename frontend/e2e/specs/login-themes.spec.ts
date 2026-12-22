import { expect, test } from '@playwright/test'

test('login themes cover the page and preserve the form across scene changes', async ({ page }) => {
  await page.emulateMedia({ reducedMotion: 'reduce', colorScheme: 'light' })
  await page.route('**/api/v1/settings/public*', route => route.fulfill({
    json: { code: 0, data: { site_name: 'Sub2API', model_plaza_enabled: true, registration_enabled: true } }
  }))
  await page.goto('/login')
  const email = page.locator('#email')
  await expect(page.locator('.auth-panel a[href="/register"]')).toBeVisible()
  await email.fill('user@example.test')
  const picker = page.locator('dialog.picker')
  const choose = async (scene: string) => {
    await page.locator('.scene-trigger').click()
    await picker.locator(scene === 'classic' ? '[data-interface="classic"]' : '[data-scene="' + scene + '"]').click()
    if (await picker.isVisible()) await page.keyboard.press('Escape')
    await expect(email).toHaveValue('user@example.test')
  }
  for (const scene of ['blue', 'sunset', 'horizon', 'tide']) {
    await choose(scene)
    const art = page.locator('.scene-bg')
    await expect(art.locator('.bg-' + scene)).toBeVisible()
    await expect(art).toHaveCSS('filter', 'none')
    const button = page.locator('form button[type="submit"]')
    const painted = await button.evaluate(el => {
      const sample = document.createElement('span')
      sample.style.background = 'var(--btn-primary-bg)'
      sample.style.color = 'var(--btn-primary-ink)'
      el.appendChild(sample)
      const colors = (node: Element) => {
        const style = getComputedStyle(node)
        return [style.backgroundImage, style.backgroundColor, style.color]
      }
      const transitions = getComputedStyle(el).transitionProperty.split(',').map(p => p.trim())
      const values = { actual: colors(el), expected: colors(sample), transitions }
      sample.remove()
      return values
    })
    // Gradients switch immediately. A separate text-color transition can flash pale text on a light button.
    expect(painted.transitions).not.toContain('all')
    expect(painted.transitions).not.toContain('color')
    expect(painted.actual).toEqual(painted.expected)
    for (const width of [1440, 920, 390]) {
      await page.setViewportSize({ width, height: 844 })
      await expect.poll(async () => (await art.boundingBox())!.height).toBeGreaterThanOrEqual(844)
      expect((await art.boundingBox())!.y).toBe(0)
      await expect.poll(() => page.evaluate(() => document.documentElement.scrollWidth)).toBe(width)
      await expect(button).toBeInViewport()
      if (scene === 'horizon') {
        const core = await art.locator('.h-core').boundingBox()
        const panel = await page.locator('.auth-panel').boundingBox()
        expect(core!.x + core!.width < panel!.x || core!.y + core!.height < panel!.y).toBe(true)
      }
    }
  }
  await choose('lake')
  await expect(page.locator('.frames img').first()).toBeVisible()
  await choose('classic')
  await expect(page.locator('.scene-bg, .login-intro')).toHaveCount(0)
  await expect(page.locator('.card-glass form')).toBeVisible()
})
