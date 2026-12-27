import { mount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import { describe, expect, it } from 'vitest'
import { en, zh } from '@/i18n/locales/cachePlanSimulation'
import CachePlanSimulation from '../CachePlanSimulation.vue'

function render(locale = 'zh') {
  const i18n = createI18n({ legacy: false, locale, messages: {
    zh: { cachePlanSimulation: zh }, en: { cachePlanSimulation: en }
  } })
  return mount(CachePlanSimulation, {
    props: { targetPct: 95, lossPct: 2, hours: 24 },
    global: { plugins: [i18n] }
  })
}

describe('CachePlanSimulation', () => {
  it('shows the coverage of the whole token top-up while preserving the original zero reuse', async () => {
    const wrapper = render()
    const [count, average] = wrapper.findAll('input[type="number"]')
    await count.setValue('1')
    await average.setValue('1')
    expect(wrapper.get('[data-testid="cache-simulation-coverage"]').text()).toContain('100%')
    expect(wrapper.get('output').text()).toContain('复用 0')
  })

  it('labels synthetic results, shows the interruption and lets the admin inspect recovery', async () => {
    const wrapper = render()
    expect(wrapper.text()).toContain('离线模拟')
    expect(wrapper.text()).toContain('计费')
    expect(wrapper.text()).toContain('10,000,000')
    expect(wrapper.text()).toContain('95.23%')
    expect(wrapper.text()).toContain('1 / 49')
    expect(wrapper.get('[role="img"]').attributes('aria-label')).toContain('复用率')
    const cursor = wrapper.get('input[type="range"]')
    expect(wrapper.get('output').text()).toContain('中断')
    await cursor.setValue('27')
    expect(wrapper.get('output').text()).toContain('恢复')
    await cursor.setValue('1')
    expect(wrapper.get('output').text()).toContain('冷启动')
  })

  it('reports the shortfall for a cold-only session and handles invalid edits without stale results', async () => {
    const wrapper = render()
    const count = wrapper.get('input[type="number"]')
    await count.setValue('1')
    expect(wrapper.text()).toContain('不可达')
    expect(wrapper.text()).toContain('95 个百分点')
    expect(wrapper.text()).toContain('没有后续请求')
    expect(wrapper.find('input[type="range"]').exists()).toBe(false)
    expect(wrapper.get('output').text()).toContain('冷启动')
    await count.setValue('')
    expect(wrapper.get('[role="alert"]').text()).toContain('1')
    expect(wrapper.find('[role="img"]').exists()).toBe(false)
    await count.setValue('2')
    expect(wrapper.text()).toContain('45%')
  })

  it('hides results for invalid plans or inputs and recognizes an exact match', async () => {
    const wrapper = render()
    await wrapper.setProps({ lossPct: -1 })
    expect(wrapper.get('[role="alert"]').text()).toBe(zh.invalidPlan)
    expect(wrapper.find('output').exists()).toBe(false)
    await wrapper.setProps({ lossPct: 0, targetPct: 0 })
    const [count, , cap] = wrapper.findAll('input[type="number"]')
    await count.setValue('2')
    await cap.setValue('0')
    expect(wrapper.text()).toContain(zh.matched)
    expect(wrapper.get('output').text()).toContain('复用 0')
    await cap.setValue('101')
    expect(cap.attributes('aria-invalid')).toBe('true')
    expect(wrapper.find('output').exists()).toBe(false)
  })

  it('keeps the target independent of simulated reuse and reacts to loss settings and local edits', async () => {
    const wrapper = render('en')
    expect(wrapper.text()).toContain('Offline simulation')
    await wrapper.setProps({ targetPct: 100, hours: 72 })
    expect(wrapper.text()).toContain('72 h')
    expect(wrapper.text()).toContain('95.23%')
    const [count, average, cap, severity] = wrapper.findAll('input[type="number"]')
    await count.setValue('5')
    await average.setValue('100')
    await cap.setValue('80')
    await severity.setValue('25')
    await wrapper.setProps({ targetPct: 63, lossPct: 25 })
    expect(wrapper.text()).toContain('61.6%')
    expect(wrapper.text()).toContain('65.6%')
    expect(wrapper.text()).toContain('1.4 percentage points')
    expect(wrapper.get('output').text()).toContain('60')
    await wrapper.setProps({ lossPct: 0 })
    expect(wrapper.text()).toContain('0 / 4')
    expect(wrapper.text()).not.toContain('61.6%')
    expect(wrapper.text()).not.toContain('cachePlanSimulation.')
  })
})
