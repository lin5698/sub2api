import { describe, expect, it } from 'vitest'
import { emptyModelPricing, fillPricingSnapshots, pricingModelNames, uncoveredPricingModels } from '../channelPricingSnapshot'

describe('channel price snapshots', () => {
  it('does not turn absent image dimensions into manual zero rates during bulk fill', () => {
    const result = fillPricingSnapshots([emptyModelPricing('text'), emptyModelPricing('image')], new Map([
      ['text', { found: true, input_price: 1e-6, output_price: 2e-6, image_input_price: 0, image_output_price: 0 }],
      ['image', { found: true, input_price: 1e-6, output_price: 2e-6, image_input_price: 4e-6, image_output_price: 0 }]
    ]))
    expect(result.pricing[0]).toMatchObject({ image_input_price: null, image_output_price: null })
    expect(result.pricing[1]).toMatchObject({ image_input_price: 4, image_output_price: null })
  })

  it('keeps native CNY rates live even if all cache fields are present', () => {
    const native = { found: true, native_cny: true, currency: 'CNY' as const, input_price: 1e-6, output_price: 4e-6, cache_read_price: 0 }
    const result = fillPricingSnapshots([emptyModelPricing('deepseek'), emptyModelPricing('glm')], new Map([
      ['deepseek', { ...native, snapshot_ready: false }],
      ['glm', { ...native, snapshot_ready: true, cache_write_price: 0 }]
    ]))
    expect(result.missing).toEqual([])
    expect(result.filled).toBe(0)
    expect(result.native).toBe(2)
    for (const entry of result.pricing) {
      expect(entry).toMatchObject({ input_price: null, output_price: null, cache_write_price: null,
        nativePreview: { input_price: 1e-6, output_price: 4e-6 } })
    }
  })

  it('fills USD and previews CNY with existing service and reasoning multipliers', () => {
    const rates = { fast_multiplier: 1.7, flex_multiplier: '0.8', reasoning_effort_multipliers: { high: 1.6 } }
    const entry = { ...emptyModelPricing('usd'), ...rates, models: ['usd', 'native'] }
    const common = { found: true, input_price: 3e-6, output_price: 9e-6, reasoning_effort_multipliers: { high: 3 } }
    const native = { ...common, currency: 'CNY' as const, native_cny: true }
    const result = fillPricingSnapshots([entry], new Map([['usd', common], ['native', native]]))
    expect(result.pricing[0]).toMatchObject({ ...rates, models: ['usd'], input_price: 3, output_price: 9 })
    expect(result.pricing[1]).toMatchObject({ ...rates, models: ['native'], input_price: null, output_price: null, nativePreview: native })
    expect(result).toMatchObject({ filled: 1, native: 1, missing: [] })
  })

  it('does not materialize missing catalog rates on a multiplier-only card', () => {
    const entry = { ...emptyModelPricing('rolling'), fast_multiplier: 1.5 }
    const price = { found: true, currency: 'USD' as const, input_price: 1e-6, output_price: 0, cache_read_price: 0, cache_write_price: 0 }
    const missing = fillPricingSnapshots([entry], new Map([['rolling', { ...price, snapshot_ready: false }]]))
    expect(missing).toMatchObject({ filled: 0, missing: ['rolling'] })
    expect(missing.pricing[0]).toMatchObject({ fast_multiplier: 1.5, output_price: null, cache_write_price: null })
    const ready = fillPricingSnapshots([entry], new Map([['rolling', { ...price, snapshot_ready: true }]]))
    expect(ready.pricing[0]).toMatchObject({ fast_multiplier: 1.5, output_price: 0, cache_write_price: 0 })
  })

  it('rejects invalid native prices and clears stale previews', () => {
    const native = { found: true, currency: 'CNY' as const, native_cny: true, input_price: 1e-6, output_price: 2e-6 }
    const entries = ['missing', 'invalid', 'partial'].map(model => ({ ...emptyModelPricing(model), nativePreview: native }))
    const result = fillPricingSnapshots(entries, new Map([
      ['missing', { ...native, found: false }], ['invalid', { ...native, cache_write_1h_price: -1 }],
      ['partial', { ...native, output_price: undefined }]
    ]))
    expect(result).toMatchObject({ filled: 0, native: 0, missing: ['missing', 'invalid', 'partial'] })
    for (const entry of result.pricing) expect(entry.nativePreview).toBeUndefined()
  })

  it('splits different currencies and preserves explicit zero prices', () => {
    const entry = { ...emptyModelPricing('gpt'), models: ['gpt', 'deepseek', 'missing'] }
    const result = fillPricingSnapshots([entry], new Map([
      ['gpt', { found: true, currency: 'USD' as const, input_price: 3e-6, output_price: 15e-6 }],
      ['deepseek', { found: true, currency: 'CNY' as const, input_price: 2e-6, output_price: 4e-6, cache_read_price: 0, cache_write_price: 0 }]
    ]))
    expect(result.filled).toBe(2)
    expect(result.missing).toEqual(['missing'])
    expect(result.pricing[0]).toMatchObject({ models: ['gpt'], currency: 'USD', input_price: 3, output_price: 15 })
    expect(result.pricing[1]).toMatchObject({ models: ['deepseek'], currency: 'CNY', cache_read_price: 0, cache_write_price: 0 })
    expect(result.pricing[2]).toMatchObject({ models: ['missing'], input_price: null })
  })

  it('converts a 12h per-token price and keeps missing distinct from free', () => {
    const price = { found: true, input_price: 1e-6, output_price: 2e-6 }
    const result = fillPricingSnapshots(['paid', 'free', 'absent'].map(emptyModelPricing), new Map([
      ['paid', { ...price, cache_write_12h_price: 4e-6 }],
      ['free', { ...price, cache_write_12h_price: 0 }],
      ['absent', { ...price, cache_write_12h_price: null }]
    ]))
    expect(result.pricing.map(entry => entry.cache_write_12h_price)).toEqual([4, 0, null])
  })

  it('skips an invalid 12h price and preserves manual 12h and ultrafast settings', () => {
    const entries = [
      emptyModelPricing('invalid'),
      { ...emptyModelPricing('manual'), cache_write_12h_price: 0 },
      { ...emptyModelPricing('multiplier'), ultrafast_multiplier: '1.25' }
    ]
    const price = { found: true, input_price: 1e-6, output_price: 2e-6 }
    const result = fillPricingSnapshots(entries, new Map([
      ['invalid', { ...price, cache_write_12h_price: -1 }],
      ['manual', { ...price, cache_write_12h_price: 3e-6 }],
      ['multiplier', { ...price, cache_write_12h_price: null }]
    ]))
    expect(result.pricing).toEqual(entries)
    expect(result.filled).toBe(0)
    expect(result.missing).toEqual(['invalid'])
  })

  it('converts a 1h per-token price and keeps missing distinct from free', () => {
    const price = { found: true, input_price: 1e-6, output_price: 2e-6 }
    const result = fillPricingSnapshots(['paid', 'free', 'absent'].map(emptyModelPricing), new Map([
      ['paid', { ...price, cache_write_1h_price: 4e-6 }],
      ['free', { ...price, cache_write_1h_price: 0 }],
      ['absent', { ...price, cache_write_1h_price: null }]
    ]))
    expect(result.pricing.map(entry => entry.cache_write_1h_price)).toEqual([4, 0, null])
  })

  it('skips an invalid 1h price and preserves manual 1h and fast settings', () => {
    const entries = [
      emptyModelPricing('invalid'),
      { ...emptyModelPricing('manual'), cache_write_1h_price: 0 },
      { ...emptyModelPricing('multiplier'), fast_multiplier: '1.25' }
    ]
    const price = { found: true, input_price: 1e-6, output_price: 2e-6 }
    const result = fillPricingSnapshots(entries, new Map([
      ['invalid', { ...price, cache_write_1h_price: -1 }],
      ['manual', { ...price, cache_write_1h_price: 3e-6 }],
      ['multiplier', { ...price, cache_write_1h_price: null }]
    ]))
    expect(result.pricing.slice(0, 2)).toEqual(entries.slice(0, 2))
    expect(result.pricing[2]).toMatchObject({ input_price: 1, output_price: 2, fast_multiplier: '1.25' })
    expect(result.filled).toBe(1)
    expect(result.missing).toEqual(['invalid'])
  })

  it('protects partial, zero, timed, manual CNY and non-token prices even with valid snapshots', () => {
    const timed = emptyModelPricing('timed')
    timed.time_pricing.periods.push({ start_time: '08:00:00', end_time: '10:00:00', multiplier: 2 })
    const entries = [
      { ...emptyModelPricing('a'), input_price: 0 },
      { ...emptyModelPricing('b'), output_price: 8 },
      timed,
      { ...emptyModelPricing('c'), currency: 'CNY' as const },
      { ...emptyModelPricing('d'), billing_mode: 'image' as const, per_request_price: 1 }
    ]
    const price = { found: true, input_price: 3e-6, output_price: 9e-6 }
    const result = fillPricingSnapshots(entries, new Map(entries.map(entry => [entry.models[0], price])))
    expect(result.pricing).toEqual(entries)
    expect(result.filled).toBe(0)
    expect(result.missing).toEqual([])
  })

  it('never turns incomplete, invalid or missing prices into zero', () => {
    const entries = ['missing', 'cny', 'nan'].map(emptyModelPricing)
    const result = fillPricingSnapshots(entries, new Map([
      ['missing', { found: false }],
      ['cny', { found: true, currency: 'CNY' as const, input_price: 2e-6, output_price: 4e-6 }],
      ['nan', { found: true, input_price: NaN, output_price: 1e-6 }]
    ]))
    expect(result.filled).toBe(0)
    expect(result.pricing).toEqual(entries)
    expect(result.missing).toEqual(['missing', 'cny', 'nan'])
  })

  it('deduplicates across groups and respects existing wildcard pricing', () => {
    expect(uncoveredPricingModels([emptyModelPricing('gpt-*')], ['gpt-a', 'new', 'NEW', 'deepseek', '*']))
      .toEqual(['NEW', 'deepseek'])
  })

  it('uses channel mapping targets only for channel-mapped billing', () => {
    const mapping = { alias: 'gpt-real', 'test-*': 'deepseek-real', 'test-long*': 'qwen-real' }
    expect(pricingModelNames(['alias', 'test-a', 'test-longer', 'other'], mapping, 'channel_mapped'))
      .toEqual(['gpt-real', 'deepseek-real', 'qwen-real', 'other'])
    expect(pricingModelNames(['alias'], mapping, 'requested')).toEqual(['alias'])
  })
})
