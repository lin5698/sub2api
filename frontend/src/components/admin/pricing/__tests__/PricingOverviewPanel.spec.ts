/**
 * 价格总表面板的组件测试。
 *
 * 面板调用的是生产 API 模块（@/api/admin）与生产判定函数，
 * 这里只替换数据来源（mock adminAPI），不断言任何被测逻辑的副本。
 */
import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import PricingOverviewPanel from '../PricingOverviewPanel.vue'
import type { Channel, ChannelModelPricing } from '@/api/admin/channels'

const { listChannels, getGroups, getModelDefaultPricing } = vi.hoisted(() => ({
  listChannels: vi.fn(),
  getGroups: vi.fn(),
  getModelDefaultPricing: vi.fn()
}))

vi.mock('@/api/admin', () => ({
  adminAPI: {
    channels: { list: listChannels, getModelDefaultPricing },
    groups: { getAll: getGroups }
  }
}))

// t() 返回 key（带参数时把参数一起带上，方便断言条数/范围等具体值）
vi.mock('vue-i18n', () => ({
  useI18n: () => ({
    t: (key: string, params?: Record<string, unknown>) =>
      params ? `${key}${JSON.stringify(params)}` : key
  })
}))

function rule(partial: Partial<ChannelModelPricing>): ChannelModelPricing {
  return {
    currency: 'USD',
    platform: 'openai',
    models: [],
    billing_mode: 'token',
    input_price: null,
    output_price: null,
    cache_write_price: null,
    cache_read_price: null,
    image_input_price: null,
    image_output_price: null,
    per_request_price: null,
    intervals: [],
    time_pricing: null,
    ...partial
  }
}

function channel(partial: Partial<Channel>): Channel {
  return {
    id: 1,
    name: 'channel-a',
    description: '',
    status: 'active',
    billing_model_source: 'requested',
    restrict_models: false,
    group_ids: [],
    model_pricing: [],
    model_mapping: {},
    apply_pricing_to_account_stats: false,
    account_stats_pricing_rules: [],
    created_at: '',
    updated_at: '',
    ...partial
  } as Channel
}

async function mountPanel() {
  const wrapper = mount(PricingOverviewPanel)
  await flushPromises()
  return wrapper
}

describe('PricingOverviewPanel', () => {
  beforeEach(() => {
    vi.resetAllMocks()
    listChannels.mockResolvedValue({ items: [], total: 0 })
    getGroups.mockResolvedValue([])
    getModelDefaultPricing.mockResolvedValue({ found: true, snapshot_ready: true })
  })

  it('does not expose a partial rule list and reloads all pages on retry', async () => {
    const first = channel({ id: 1, model_pricing: [rule({ models: ['first'] })] })
    const second = channel({ id: 2, model_pricing: [rule({ models: ['second'] })] })
    listChannels.mockResolvedValueOnce({ items: [first], total: 2 })
      .mockResolvedValueOnce({ items: [], total: 2 })
      .mockResolvedValueOnce({ items: [first], total: 2 })
      .mockResolvedValueOnce({ items: [second], total: 2 })
    const wrapper = await mountPanel()
    expect(wrapper.findAll('[data-testid="price-row"]')).toHaveLength(0)
    expect(wrapper.get('[data-testid="detect"]').attributes('disabled')).toBeDefined()
    await wrapper.get('[role="alert"] button').trigger('click')
    await flushPromises()
    const rows = wrapper.findAll('[data-testid="price-row"]')
    expect(rows).toHaveLength(2)
    expect(rows[1].text()).toContain('second')
  })

  it('renders configured prices per rule and scope', async () => {
    listChannels.mockResolvedValue({
      items: [
        channel({
          id: 1,
          name: 'channel-a',
          model_pricing: [
            rule({
              models: ['gpt-5'],
              input_price: 3e-6,
              output_price: 15e-6,
              cache_read_price: 0.3e-6,
              cache_write_price: 3.75e-6
            })
          ]
        })
      ],
      total: 1
    })

    const wrapper = await mountPanel()
    const rows = wrapper.findAll('[data-testid="price-row"]')

    expect(rows).toHaveLength(1)
    expect(rows[0].text()).toContain('gpt-5')
    expect(rows[0].text()).toContain('USD')
    expect(rows[0].text()).toContain('admin.pricing.units.token')
    // 每百万 token 的展示值（per-token × 1e6）
    expect(rows[0].text()).toContain('3')
    expect(rows[0].text()).toContain('15')
    expect(rows[0].text()).toContain('0.3')
    expect(rows[0].text()).toContain('3.75')
    expect(rows[0].text()).toContain('admin.pricing.sources.manual')
    expect(rows[0].text()).toContain('admin.pricing.table.scopeChannel')
  })

  it('filters rows by model name', async () => {
    listChannels.mockResolvedValue({
      items: [
        channel({
          id: 1,
          model_pricing: [
            rule({ models: ['gpt-5'], input_price: 1e-6, output_price: 2e-6 }),
            rule({ models: ['claude-sonnet-4'], input_price: 3e-6, output_price: 15e-6 })
          ]
        })
      ],
      total: 1
    })

    const wrapper = await mountPanel()
    expect(wrapper.findAll('[data-testid="price-row"]')).toHaveLength(2)

    await wrapper.find('[data-testid="filter-model"]').setValue('claude')
    await flushPromises()

    const rows = wrapper.findAll('[data-testid="price-row"]')
    expect(rows).toHaveLength(1)
    expect(rows[0].text()).toContain('claude-sonnet-4')
  })

  it('filters rows by currency', async () => {
    listChannels.mockResolvedValue({
      items: [
        channel({
          id: 1,
          model_pricing: [
            rule({ models: ['gpt-5'], input_price: 1e-6, output_price: 2e-6 }),
            rule({
              models: ['deepseek-chat'],
              currency: 'CNY',
              input_price: 2e-6,
              output_price: 4e-6,
              cache_read_price: 0,
              cache_write_price: 0
            })
          ]
        })
      ],
      total: 1
    })

    const wrapper = await mountPanel()
    const select = wrapper.find('[data-testid="filter-currency"]')
    const options = select.findAll('option').map(option => option.element.value)
    expect(options).toContain('USD')
    expect(options).toContain('CNY')

    await select.setValue('CNY')
    await flushPromises()

    const rows = wrapper.findAll('[data-testid="price-row"]')
    expect(rows).toHaveLength(1)
    expect(rows[0].text()).toContain('deepseek-chat')
    expect(rows[0].text()).toContain('CNY')
  })

  it('filters only confirmed currencies and displays inherited card rates after detection', async () => {
    listChannels.mockResolvedValue({
      items: [channel({ model_pricing: [
        rule({ models: ['minimax-m4', 'catalog', 'unpriced', 'timeout'], fast_multiplier: 2 }),
        rule({ models: ['manual'], input_price: 0, output_price: 1e-6, cache_write_price: 0 })
      ] })],
      total: 1
    })
    getModelDefaultPricing.mockImplementation(async (model: string) => {
      if (model === 'timeout') throw new Error('timeout')
      if (model === 'unpriced') return { found: false }
      if (model === 'catalog') return { found: true, currency: 'USD', input_price: 2e-6, output_price: 4e-6 }
      return {
        found: true, native_cny: true, currency: 'CNY', input_price: 5e-6, output_price: 20e-6,
        cache_read_price: 0.3e-6, cache_write_price: 5e-6, cache_write_as_input: true
      }
    })

    const wrapper = await mountPanel()
    const select = wrapper.get('[data-testid="filter-currency"]')
    const rows = () => wrapper.findAll('[data-testid="price-row"]').map(row => row.findAll('td').map(td => td.text()))
    expect(rows()[0][1]).toBe('admin.pricing.table.followsCard')
    expect(getModelDefaultPricing).not.toHaveBeenCalled()
    await select.setValue('USD')
    expect(rows().map(row => row[0])).toEqual(['manual'])

    await wrapper.get('[data-testid="detect"]').trigger('click')
    await flushPromises()
    expect(rows().map(row => row[0])).toEqual(['catalog', 'manual'])
    expect(rows()[0].slice(4, 8)).toEqual(['2', '4', '—', '—'])
    expect(rows()[1].slice(4, 8)).toEqual(['0', '1', '—', '0'])
    await select.setValue('CNY')
    expect(rows()).toHaveLength(1)
    expect(rows()[0].slice(4, 8)).toEqual(['5', '20', '0.3', 'admin.pricing.table.writeAsInput'])
    await select.setValue('')
    expect(rows()[2][1]).toBe('admin.pricing.table.followsCard')
    expect(rows()[2][9]).toBe('admin.pricing.table.cardUnusable')
    expect(rows()[3][1]).toBe('admin.pricing.table.followsCard')
    expect(rows()[3][9]).toBe('admin.pricing.table.cardFailed')
  })

  it('clears a stale currency filter only when a repeat detection no longer finds that currency', async () => {
    listChannels.mockResolvedValue({
      items: [channel({ model_pricing: [rule({ models: ['m'] })] })], total: 1
    })
    const usd = { found: true, currency: 'USD', input_price: 1e-6, output_price: 2e-6 }
    getModelDefaultPricing.mockResolvedValueOnce(usd).mockResolvedValueOnce(usd).mockRejectedValueOnce(new Error('timeout'))
    const wrapper = await mountPanel()
    const detect = async () => {
      await wrapper.get('[data-testid="detect"]').trigger('click')
      await flushPromises()
    }
    const select = wrapper.get<HTMLSelectElement>('[data-testid="filter-currency"]')
    await detect()
    await select.setValue('USD')
    await detect()
    expect(select.element.value).toBe('USD')
    await detect()
    expect(select.element.value).toBe('')
    expect(wrapper.get('[data-testid="price-row"]').text()).toContain('admin.pricing.table.cardFailed')
  })

  it('paginates rows client-side and reports the visible range', async () => {
    const models = Array.from({ length: 60 }, (_, index) => `model-${index}`)
    listChannels.mockResolvedValue({
      items: [
        channel({
          id: 1,
          model_pricing: [rule({ models, input_price: 1e-6, output_price: 2e-6 })]
        })
      ],
      total: 1
    })

    const wrapper = await mountPanel()
    expect(wrapper.findAll('[data-testid="price-row"]')).toHaveLength(50)
    expect(wrapper.get('[data-testid="total-count"]').text()).toContain('60')
    expect(wrapper.get('[data-testid="row-range"]').text()).toContain('50')

    await wrapper.find('[data-testid="next-page"]').trigger('click')
    await flushPromises()

    const rows = wrapper.findAll('[data-testid="price-row"]')
    expect(rows).toHaveLength(10)
    expect(rows[0].text()).toContain('model-50')
  })

  it('shows the empty state when no pricing rule data exists', async () => {
    const wrapper = await mountPanel()
    expect(wrapper.findAll('[data-testid="price-row"]')).toHaveLength(0)
    expect(wrapper.text()).toContain('admin.pricing.table.empty')
  })

  it('shows the default price card column only after a detection run', async () => {
    listChannels.mockResolvedValue({
      items: [
        channel({
          id: 1,
          model_pricing: [rule({ models: ['gpt-5'], input_price: 1e-6, output_price: 2e-6 })]
        })
      ],
      total: 1
    })
    getModelDefaultPricing.mockResolvedValue({
      found: true,
      snapshot_ready: true,
      input_price: 3e-6,
      output_price: 15e-6
    })

    const wrapper = await mountPanel()
    expect(wrapper.get('[data-testid="price-row"]').text()).toContain('admin.pricing.table.cardNotProbed')

    await wrapper.find('[data-testid="detect"]').trigger('click')
    await flushPromises()

    expect(getModelDefaultPricing).toHaveBeenCalledWith('gpt-5', expect.anything())
    expect(wrapper.get('[data-testid="price-row"]').text()).toContain('admin.pricing.table.cardUsable')
  })
})
