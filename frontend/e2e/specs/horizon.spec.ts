import { expect, test } from '@playwright/test'

test('mobile portal keeps the horizon artwork clear of the dashboard title', async ({ page }) => {
  await page.emulateMedia({ reducedMotion: 'reduce' })
  await page.goto('/e2e/harness/select.html')
  await page.addStyleTag({ url: '/src/style.css' })
  await page.addScriptTag({ type: 'module', content: `
    import { createApp, h } from '/@id/vue'
    import SceneArt from '/src/components/portal/SceneArt.vue'
    import { choose, initScene } from '/src/composables/useScene.ts'
    choose('horizon')
    initScene()
    document.body.replaceChildren()
    createApp({ render: () => [
      h(SceneArt, { class: 'portal-scene-bg' }),
      h('h1', { class: 'page-title scene-title', style: 'position:absolute; left:12px; top:66px' }, '管理控制台')
    ] }).mount(document.body)
  ` })
  const art = page.locator('.hole')
  await expect(art.locator('.h-flow path').first()).toBeAttached()
  await page.evaluate(() => document.fonts.ready)
  const desktopWidth = await art.evaluate(el => getComputedStyle(el).width)
  for (const width of [320, 390, 600]) {
    await page.setViewportSize({ width, height: 844 })
    for (const dark of [true, false]) {
      await page.locator('html').evaluate((root, mode) => root.classList.toggle('dark', mode), dark)
      // Read both boxes in the same frame after the responsive type has settled.
      await expect.poll(() => art.evaluate(el => {
        const title = document.querySelector('h1')!.getBoundingClientRect()
        return el.getBoundingClientRect().left - title.right
      }), { message: 'the orbital paths must clear the title' }).toBeGreaterThan(0)
      const box = await art.boundingBox()
      expect(box!.width).toBeCloseTo(box!.height)
      await expect(art.locator('.h-core')).toBeInViewport()
    }
  }
  // The home and login scenes use the same SVG without the portal background class.
  await page.locator('.portal-scene-bg').evaluate(el => el.classList.remove('portal-scene-bg'))
  await expect(art).toHaveCSS('width', desktopWidth)
})
