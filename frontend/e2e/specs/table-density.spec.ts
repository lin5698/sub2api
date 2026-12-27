import { expect, test, type Page } from '@playwright/test'

// Render both real routes with the multi-line cells that determine their row heights.
async function openList(page: Page, view: 'accounts' | 'groups', locale = 'zh', withCapacity = false) {
  const user = { id: 1, role: 'admin', username: 'admin', email: 'admin@example.test', status: 'active', balance: 0 }
  await page.addInitScript(({ user, locale }) => {
    localStorage.setItem('auth_user', JSON.stringify(user))
    localStorage.setItem('auth_token', 'local-ui-fixture')
    localStorage.setItem('admin_guide_1_admin_v4_interactive', 'true')
    localStorage.setItem('sub2api_locale', locale)
    localStorage.setItem('sub2.home.scene', 'lake')
  }, { user, locale })
  const groups = Array.from({ length: 100 }, (_, i) => ({
    id: i + 1, name: (i >= 96 ? 'Long group name ' : 'API 分组 ') + (i + 1), platform: 'openai', status: 'active',
    subscription_type: 'standard', rate_multiplier: 1, account_count: 4, active_account_count: 4,
  }))
  const accounts = groups.map(group => ({
    id: group.id, name: 'account-' + group.id + '.example.test', type: 'apikey', platform: 'openai',
    status: 'active', schedulable: true, concurrency: 5, priority: 1, rate_multiplier: 1,
    groups: [group], group_ids: [group.id], extra: {}, credentials: {},
  }))
  const data: Record<string, unknown> = {
    '/auth/me': user,
    '/settings/public': { site_name: 'Sub2API', table_default_page_size: 20 },
    '/admin/groups/all': groups,
    '/admin/groups/capacity-summary': withCapacity ? [{
      group_id: 1, concurrency_used: 2, concurrency_max: 10, sessions_used: 3,
      sessions_max: 20, rpm_used: 4, rpm_max: 321,
    }] : [],
    '/admin/groups/usage-summary': groups.map(group => ({
      group_id: group.id, today_cost: 1, yesterday_cost: 2, total_cost: 100,
    })),
    '/admin/accounts/today-stats/batch': { stats: {} },
    '/admin/accounts/upstream-balances': {
      items: accounts.map(account => ({
        account_id: account.id, name: account.name, platform: account.platform, account_type: account.type,
        source: 'relay.example.test', source_id: account.id, shared: 1, templates: ['sub2api', 'newapi'],
        template: 'sub2api', threshold: 10, interval_minutes: 0, version: 1, has_access_token: false,
        state: 'ok', reading: { kind: 'wallet', amount: 128.6, unit: 'USD' }, success_at: '2026-12-27T06:00:00Z',
      })),
      wallet_count: accounts.length, wallet_total: 12860, excluded_count: 0,
    },
  }
  await page.route('**/api/v1/**', route => {
    const url = new URL(route.request().url())
    const path = url.pathname.slice('/api/v1'.length)
    if (path === '/admin/groups' || path === '/admin/accounts') {
      const page = Number(url.searchParams.get('page'))
      const size = Number(url.searchParams.get('page_size'))
      const start = (page - 1) * size
      const total = path === '/admin/groups' ? 233 : 883
      const items = (path === '/admin/groups' ? groups : accounts).slice(0, size).map((item, index) => {
        const id = start + index + 1
        if (path === '/admin/accounts' && size === 100 && id % 2 === 0) {
          const memberships = groups.slice(-4)
          return { ...item, id, groups: memberships, group_ids: memberships.map(group => group.id) }
        }
        return { ...item, id }
      })
      return route.fulfill({ json: { code: 0, data: { items, page, page_size: size, total, pages: Math.ceil(total / size) } } })
    }
    return route.fulfill({ json: { code: 0, data: data[path] ?? [] } })
  })
  await page.goto('/admin/' + view)
  await expect(page.locator('.table-wrapper tbody tr[data-row-id]')).toHaveCount(20)
  if (view === 'groups') {
    await expect(page.locator('.table-wrapper tbody tr').first()).toContainText('100.00 Credit')
    await expect(page.locator('.layout-section-fixed > p')).toBeVisible()
  }
  await page.evaluate(() => document.fonts.ready)
}

for (const view of ['accounts', 'groups'] as const) {
  test(view + ' gives desktop space to rows and keeps pagination reachable', async ({ page }) => {
    await page.setViewportSize({ width: 1440, height: 800 })
    await openList(page, view)
    const scroller = page.locator('.table-wrapper')
    const pager = page.locator('.page-size-select')
    await expect(pager).toBeInViewport({ ratio: 1 })
    const dimensions = await scroller.evaluate(el => {
      const top = el.querySelector('thead')!.getBoundingClientRect().bottom
      const bottom = el.getBoundingClientRect().top + el.clientHeight
      const visible = [...el.querySelectorAll('tr[data-row-id]')].filter(row => {
        const box = row.getBoundingClientRect()
        return box.top >= top - 1 && box.bottom <= bottom + 1
      }).length
      const gap = innerHeight - document.querySelector('.page-size-select')!.getBoundingClientRect().bottom
      return { visible, gap }
    })
    expect(dimensions.gap).toBeGreaterThanOrEqual(0)
    expect(dimensions.gap).toBeLessThanOrEqual(36)
    expect(dimensions.visible).toBeGreaterThanOrEqual(6)
    await scroller.evaluate(el => { el.scrollTop = el.scrollHeight })
    await expect(scroller.locator('tr[data-row-id]').last()).toBeInViewport()
    await expect(scroller.locator('thead')).toBeInViewport()
    await page.locator('.table-page-layout nav').getByText('2', { exact: true }).click()
    await expect(scroller.locator('tr[data-row-id="21"]')).toBeInViewport()
    await expect(pager).toBeInViewport({ ratio: 1 })
  })
}

test('balance refresh stays clear of sticky actions on common laptop widths', async ({ page }) => {
  await page.setViewportSize({ width: 1366, height: 768 })
  await openList(page, 'accounts')
  const refresh = page.locator('tr[data-row-id="1"]').getByTestId('upstream-balance-refresh')
  await expect(refresh).toBeVisible()
  for (const width of [1366, 1280, 1440]) {
    await page.setViewportSize({ width, height: 768 })
    await expect.poll(() => refresh.evaluate(button => {
      const { left, top, width, height } = button.getBoundingClientRect()
      return [2, width / 2, width - 2].every(x => button.contains(document.elementFromPoint(left + x, top + height / 2)))
    }), { message: 'Refresh control should be clickable at ' + width + 'px', timeout: 2000 }).toBe(true)
  }
})

test('bulk actions leave a usable scroll area on a short laptop screen', async ({ page }) => {
  await page.setViewportSize({ width: 1060, height: 560 })
  await openList(page, 'accounts', 'en')
  const scroller = page.locator('.table-wrapper')
  await scroller.locator('tbody input[type=checkbox]').first().check()
  await expect(page.getByRole('button', { name: 'Clear selection', exact: true })).toBeVisible()
  await expect.poll(() => scroller.evaluate(el => el.clientHeight - el.querySelector('thead')!.clientHeight))
    .toBeGreaterThanOrEqual(100)
  await page.setViewportSize({ width: 390, height: 844 })
  await expect(page.locator('.mobile-mode [data-field="name"]')).toHaveCount(20)
  expect(await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth)).toBe(0)
})

test('virtualized accounts reach the last variable-height row and reset when page size changes', async ({ page }) => {
  await page.setViewportSize({ width: 1440, height: 800 })
  await openList(page, 'accounts')
  const scroller = page.locator('.table-wrapper')
  const changeSize = async (size: number) => {
    await page.locator('.page-size-select button').click()
    await page.getByRole('option', { name: String(size), exact: true }).click()
  }
  await changeSize(100)
  await expect(scroller.locator('tr[data-row-id="2"]')).toContainText('Long group name')
  expect(await scroller.evaluate(el => el.querySelector('tr[data-row-id="2"]')!.clientHeight >
    el.querySelector('tr[data-row-id="1"]')!.clientHeight)).toBe(true)
  await expect(scroller.locator('tr[data-row-id="100"]')).toHaveCount(0)
  await expect(async () => {
    await scroller.evaluate(el => { el.scrollTop = el.scrollHeight })
    await expect(scroller.locator('tr[data-row-id="100"]')).toBeInViewport({ timeout: 500 })
  }).toPass({ timeout: 5000 })
  await expect(scroller.locator('thead')).toBeInViewport()
  await changeSize(20)
  await expect(scroller.locator('tr[data-row-id]')).toHaveCount(20)
  await expect(scroller.locator('tr[data-row-id="1"]')).toBeInViewport()
})

test('classic groups keep the total on mobile and allow tall capacity cells on desktop', async ({ page }) => {
  await page.addInitScript(() => localStorage.setItem('sub2.interface', 'classic'))
  await page.setViewportSize({ width: 1440, height: 800 })
  await openList(page, 'groups', 'zh', true)
  const first = page.locator('tr[data-row-id="1"]')
  await expect(first).toContainText('321')
  await expect(first).toBeInViewport()
  await page.setViewportSize({ width: 390, height: 844 })
  await expect(page.getByTestId('groups-total-readout')).toBeInViewport({ ratio: 1 })
  await expect(page.getByTestId('groups-total-readout')).toContainText('233')
})
