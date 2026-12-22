import { afterEach, describe, expect, it, vi } from 'vitest'
import { mount } from '@vue/test-utils'
import { ref } from 'vue'

import DateRangePicker from '../DateRangePicker.vue'

const messages: Record<string, string> = {
  'dates.today': 'Today',
  'dates.yesterday': 'Yesterday',
  'dates.last24Hours': 'Last 24 Hours',
  'dates.last7Days': 'Last 7 Days',
  'dates.last14Days': 'Last 14 Days',
  'dates.last30Days': 'Last 30 Days',
  'dates.thisMonth': 'This Month',
  'dates.lastMonth': 'Last Month',
  'dates.startDate': 'Start Date',
  'dates.endDate': 'End Date',
  'dates.apply': 'Apply',
  'dates.selectDateRange': 'Select date range'
}

vi.mock('vue-i18n', () => ({
  useI18n: () => ({
    t: (key: string) => messages[key] ?? key,
    locale: ref('en')
  })
}))

const formatLocalDate = (date: Date): string => {
  const year = date.getFullYear()
  const month = String(date.getMonth() + 1).padStart(2, '0')
  const day = String(date.getDate()).padStart(2, '0')
  return `${year}-${month}-${day}`
}

describe('DateRangePicker', () => {
  afterEach(() => vi.useRealTimers())

  it('only applies a complete, ordered pair of calendar dates', async () => {
    const wrapper = mount(DateRangePicker, {
      props: { startDate: '2026-12-19', endDate: '2026-12-20', appliedPreset: null },
      global: { stubs: { Icon: true } }
    })
    await wrapper.get('.date-picker-trigger').trigger('click')
    const [start, end] = wrapper.findAll('input[type=date]')
    const apply = wrapper.get<HTMLButtonElement>('.date-picker-apply')
    for (const [from, to] of [['', '2026-12-20'], ['2026-12-19', ''], ['2026-12-21', '2026-12-20']]) {
      await start.setValue(from)
      await end.setValue(to)
      expect(apply.element.disabled).toBe(true)
      await apply.trigger('click')
      expect(wrapper.emitted('change')).toBeUndefined()
    }
    await start.setValue('2026-12-20')
    await apply.trigger('click')
    expect(wrapper.emitted('change')?.[0][0]).toMatchObject({ startDate: '2026-12-20', endDate: '2026-12-20' })
    wrapper.unmount()
  })

  it('keeps a selected precise interval until the user applies a different range', async () => {
    const exactRange = {
      start_time: new Date(2026, 11, 21, 0).toISOString(),
      end_time: new Date(2026, 11, 21, 15, 5, 8, 276).toISOString()
    }
    const wrapper = mount(DateRangePicker, {
      props: { startDate: '2026-12-21', endDate: '2026-12-21', exactRange },
      global: { stubs: { Icon: true } }
    })
    const trigger = wrapper.get('.date-picker-trigger')
    expect(trigger.text()).toContain('00:00:00')
    expect(trigger.text()).toContain('15:05:08.276')
    expect(trigger.attributes('title')).toBe('[' + exactRange.start_time + ', ' + exactRange.end_time + ')')
    await trigger.trigger('click')
    await wrapper.get('.date-picker-apply').trigger('click')
    expect(wrapper.emitted('change')).toBeUndefined()
    await trigger.trigger('click')
    await wrapper.findAll('.date-picker-preset').find(button => button.text() === 'Today')!.trigger('click')
    await wrapper.get('.date-picker-apply').trigger('click')
    expect(wrapper.emitted('change')?.[0][0]).toMatchObject({ preset: 'today' })
    wrapper.unmount()
  })

  it.each([
    { appliedPreset: null, calendarWeek: false, startDate: '2026-12-13' },
    { appliedPreset: null, calendarWeek: true, startDate: '2026-12-14' },
    { appliedPreset: undefined, calendarWeek: false, startDate: '2026-12-14' }
  ])('previews and applies seven days with appliedPreset=$appliedPreset, calendarWeek=$calendarWeek', async ({ appliedPreset, calendarWeek, startDate }) => {
    vi.useFakeTimers({ toFake: ['Date'] })
    vi.setSystemTime(new Date(2026, 11, 20, 12))
    const endDate = '2026-12-20'
    const wrapper = mount(DateRangePicker, {
      props: { startDate: endDate, endDate, appliedPreset, calendarWeek },
      global: { stubs: { Icon: true } }
    })
    await wrapper.get('.date-picker-trigger').trigger('click')
    await wrapper.findAll('.date-picker-preset').find(button => button.text() === 'Last 7 Days')!.trigger('click')
    expect(wrapper.get<HTMLInputElement>('input[type=date]').element.value).toBe(startDate)
    await wrapper.get('.date-picker-apply').trigger('click')
    expect(wrapper.emitted('change')?.[0]).toEqual([{ startDate, endDate, preset: '7days' }])
    wrapper.unmount()
  })

  it('uses last 24 hours as the default recognized preset', () => {
    const now = new Date()
    const yesterday = new Date(now.getTime() - 24 * 60 * 60 * 1000)

    const wrapper = mount(DateRangePicker, {
      props: {
        startDate: formatLocalDate(yesterday),
        endDate: formatLocalDate(now)
      },
      global: {
        stubs: {
          Icon: true
        }
      }
    })

    expect(wrapper.text()).toContain('Last 24 Hours')
  })

  it('emits range updates with last24Hours preset when applied', async () => {
    const now = new Date()
    const today = formatLocalDate(now)

    const wrapper = mount(DateRangePicker, {
      props: {
        startDate: today,
        endDate: today
      },
      global: {
        stubs: {
          Icon: true
        }
      }
    })

    await wrapper.find('.date-picker-trigger').trigger('click')
    const presetButton = wrapper.findAll('.date-picker-preset').find((node) =>
      node.text().includes('Last 24 Hours')
    )
    expect(presetButton).toBeDefined()

    await presetButton!.trigger('click')
    await wrapper.find('.date-picker-apply').trigger('click')

    const nowAfterClick = new Date()
    const yesterdayAfterClick = new Date(nowAfterClick.getTime() - 24 * 60 * 60 * 1000)
    const expectedStart = formatLocalDate(yesterdayAfterClick)
    const expectedEnd = formatLocalDate(nowAfterClick)

    expect(wrapper.emitted('update:startDate')?.[0]).toEqual([expectedStart])
    expect(wrapper.emitted('update:endDate')?.[0]).toEqual([expectedEnd])
    expect(wrapper.emitted('change')?.[0]).toEqual([
      {
        startDate: expectedStart,
        endDate: expectedEnd,
        preset: 'last24Hours'
      }
    ])
  })
})
