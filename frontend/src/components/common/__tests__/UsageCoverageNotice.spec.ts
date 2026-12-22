import { describe, it, expect } from 'vitest'
import { mount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import zh from '@/i18n/locales/zh'
import en from '@/i18n/locales/en'
import type { UsageStatsCoverage } from '@/types'
import UsageCoverageNotice from '../UsageCoverageNotice.vue'

const gap = {
  start_time: '2026-12-20T07:05:08.276Z', end_time: '2026-12-20T16:00:00Z',
  date: '2026-12-20', reason_code: 'billing_usage_gap'
}
const verified = { start_time: gap.end_time, end_time: '2026-12-21T07:05:08.276Z' }
const coverage: UsageStatsCoverage = {
  timezone: 'Asia/Shanghai', safe_from: gap.end_time,
  segments: [gap, verified], excluded: [gap], covered: [verified]
}

function render(props: InstanceType<typeof UsageCoverageNotice>['$props'], locale = 'zh') {
  const i18n = createI18n({ legacy: false, locale, messages: { zh, en } })
  return mount(UsageCoverageNotice, { props, global: { plugins: [i18n] } })
}

describe('UsageCoverageNotice', () => {
  it('counts every local record in a rolling window and offers an explicit verified-only selection', async () => {
    const page = render({ coverage: { ...coverage, basis: 'local' }, scope: 'admin', rollingHours: 24, selectable: true })
    expect(page.get('h3').text()).toContain('系统记录的用量')
    expect(page.text()).toContain('系统记录的全部用量明细')
    expect(page.text()).toContain('包含标注时段')
    expect(page.text()).toContain('该日部分计费记录与用量明细未能匹配')
    expect(page.text()).not.toMatch(/正在核对|缺失|缺少|丢失|本地记录/)
    expect(page.text()).toContain('待核实')
    expect(page.text()).toContain('2026-12-20 15:05:08.276')
    expect(page.text()).toContain('2026-12-22 00:00')
    expect(page.text()).toContain('移出')
    expect(page.text()).not.toMatch(/不可用|留空|未计入|缺口|无法查看/)
    expect(page.get('button').text()).toBe('仅查看此时段的用量')
    await page.get('button').trigger('click')
    expect(page.emitted('select')).toEqual([[verified]])
    await page.setProps({ coverage })
    expect(page.text()).toContain('不可用')
    expect(page.text()).not.toContain('系统记录的用量')
    page.unmount()
  })

  it.each([
    ['zh', '用量统计待核实', '用量统计已核实', '仅查看此时段的用量', '计费核验尚未完成，暂不可导出。'],
    ['en', 'Usage pending verification', 'Usage verified', 'View usage for this period', 'Billing verification is pending. Exports are currently unavailable.']
  ] as const)('distinguishes usage coverage from a separate billing review in %s', (locale, pending, checked, action, billing) => {
    const history = { ...gap, reason_code: 'raw_history_incomplete' }
    const page = render({
      coverage: { ...coverage, basis: 'local', billing_review_until: '2026-12-21T16:00:00Z',
        segments: [history, verified], excluded: [history] },
      scope: 'usage', selectable: true
    }, locale)
    const [excluded, covered] = page.findAll('li')
    expect(excluded.get('span').text()).toBe(pending)
    expect(covered.get('span').text()).toBe(checked)
    expect(page.get('button').text()).toBe(action)
    expect(({ zh, en })[locale].usageCoverage.billingExportPending).toContain(billing)
    page.unmount()
  })

  it.each(['user', 'usage', 'groups'] as const)('includes a fully unverified local period for %s', scope => {
    const all = { ...gap, reason_code: 'raw_history_incomplete' }
    const page = render({
      coverage: { basis: 'local', timezone: 'Asia/Shanghai', segments: [all], covered: [], excluded: [all] },
      scope, selectable: true
    }, 'en')
    expect(page.get('[role="status"]').text()).toContain('all usage recorded by the system')
    expect(page.text()).toContain('including the marked periods')
    expect(page.text()).toContain('predates the start of complete usage records')
    expect(page.text()).not.toMatch(/unavailable|blanks|require a complete|No verified trend|If no new gaps/i)
    expect(page.find('button').exists()).toBe(false)
    page.unmount()
  })

  it('describes one cross-day interruption and switches only to the verified portion', async () => {
    const page = render({ coverage, scope: 'admin', rollingHours: 24, selectable: true })
    expect(page.findAll('[role="status"]')).toHaveLength(1)
    const text = page.text()
    expect(text).toContain('Asia/Shanghai')
    expect(text).toContain('2026-12-20 15:05:08.276')
    expect(text).toContain('2026-12-21 00:00')
    expect(text).toContain('2026-12-21 15:05:08.276')
    expect(text).toContain('计费记录与用量明细')
    expect(text).toContain('Top 12')
    expect(text).toContain('2026-12-22 00:00')
    expect(page.get('button').attributes('aria-label')).toContain('2026-12-21 15:05:08.276')
    expect(page.emitted('select')).toBeUndefined()
    await page.get('button').trigger('click')
    expect(page.emitted('select')).toEqual([[verified]])
    page.unmount()
  })

  it('shows all intervals once and only offers exact ranges the caller supports', async () => {
    const gap2 = { start_time: verified.end_time, end_time: '2026-12-21T07:05:08.277Z', reason_code: 'backend error text' }
    const available2 = { start_time: gap2.end_time, end_time: '2026-12-22T16:00:00Z' }
    const page = render({
      coverage: {
        timezone: 'Asia/Shanghai', safe_from: gap2.end_time,
        segments: [gap, verified, gap2, available2], excluded: [gap, gap2], covered: [verified, available2]
      },
      scope: 'usage', selectable: range => range.start_time === available2.start_time
    }, 'en')
    expect(page.findAll('[role="status"]')).toHaveLength(1)
    expect(page.findAll('li')).toHaveLength(4)
    expect(page.text()).toContain('exports')
    expect(page.text()).toContain('existing records')
    expect(page.text()).toContain('Some billing and usage records for that day do not match.')
    expect(page.text()).not.toMatch(/under review|missing|lost|local records/i)
    expect(page.text()).toContain('Usage for this period is unverified')
    expect(page.text()).not.toContain('backend error text')
    expect(page.text()).not.toContain('If no new gaps')
    expect(page.findAll('button')).toHaveLength(1)
    await page.get('button').trigger('click')
    expect(page.emitted('select')).toEqual([[available2]])
    page.unmount()
  })

  it('uses the full boundary for a clipped gap and distinguishes repeated local hours', () => {
    const cut = { ...gap, start_time: '2026-11-01T05:30:00Z', end_time: '2026-11-01T06:30:00Z' }
    const page = render({
      coverage: {
        timezone: 'America/New_York', safe_from: '2026-11-01T07:00:00.000001Z',
        segments: [cut], excluded: [cut], covered: []
      },
      scope: 'user', rollingHours: 168, selectable: true
    }, 'en')
    expect(page.text()).toContain('2026-11-01 01:30 GMT-4')
    expect(page.text()).toContain('2026-11-01 01:30 GMT-5')
    expect(page.text()).toContain('2026-11-08 02:00:00.000001')
    expect(page.text()).toContain('168 hours')
    expect(page.text()).toContain('No verified trend')
    expect(page.text()).toContain('Model and group distributions')
    expect(page.find('button').exists()).toBe(false)
    page.unmount()
  })

  it('adds 24 elapsed hours when the local calendar day lasts 25 hours', () => {
    const cut = { ...gap, start_time: '2026-11-01T02:00:00Z', end_time: '2026-11-01T04:00:00Z' }
    const page = render({
      coverage: {
        timezone: 'America/New_York', safe_from: cut.end_time, segments: [cut], excluded: [cut], covered: []
      },
      scope: 'user', rollingHours: 24
    })
    expect(page.text()).toContain('2026-11-01 23:00 GMT-5')
    page.unmount()
  })

  it.each(['control_missing', 'timezone_mismatch'] as const)('does not estimate recovery for %s', reason_code => {
    const blocked = { ...gap, reason_code }
    const page = render({
      coverage: { timezone: 'UTC', segments: [blocked], excluded: [blocked], covered: [] },
      scope: 'groups', selectable: true, rollingHours: 24
    })
    expect(page.text()).toContain('分组用量汇总')
    expect(page.text()).toContain(zh.usageCoverage.reasons[reason_code])
    expect(page.text()).not.toContain('预计')
    expect(page.text()).not.toContain('趋势')
    expect(page.find('button').exists()).toBe(false)
    page.unmount()
  })

  it.each(['raw_history_incomplete', 'timezone_changed', 'day_end_mismatch', 'quarantine', 'dashboard_accepted_existing', 'repair_failed'] as const)(
    'translates the %s reason for unavailable records', reason_code => {
      const pending = { ...gap, reason_code }
      const page = render({
        coverage: { ...coverage, segments: [pending, verified], excluded: [pending] }, scope: 'usage'
      })
      expect(page.text()).toContain(zh.usageCoverage.reasons[reason_code])
      page.unmount()
    }
  )

  it('removes the notice when a refresh confirms full coverage', async () => {
    const page = render({ coverage, scope: 'user' })
    expect(page.find('button').exists()).toBe(false)
    await page.setProps({ coverage: { timezone: 'UTC', segments: [verified], covered: [verified], excluded: [] } })
    expect(page.find('[role="status"]').exists()).toBe(false)
    page.unmount()
  })
})
