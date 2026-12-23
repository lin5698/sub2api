import { describe, expect, it } from 'vitest'
import type { ModelPlazaGroup, PlazaModel } from '@/api/modelPlaza'
import { videoQuote, videoUnitPrice } from '../videoPricing'

const group = { platform: 'grok', rate_multiplier: 3, user_rate_multiplier: 2 } as ModelPlazaGroup
function model(price: number | null, tiers: [string, number | null][] = []) {
  return {
    name: 'grok-imagine-video',
    platform: 'grok',
    pricing: {
      billing_mode: 'video', per_request_price: price,
      intervals: tiers.map(([tier_label, per_request_price]) => ({ tier_label, per_request_price }))
    }
  } as PlazaModel
}

describe('canvas video estimates for the gateway default', () => {
  it('accepts custom model IDs with a published video rate and a usable tier', () => {
    expect(videoUnitPrice(model(null, [['720p', 0.6]]))).toBeUndefined()
    expect(videoUnitPrice(model(0.1, [['480p', 0]]))).toBe(0)
    expect(videoUnitPrice(model(0.1, [['720p', 0.6]]))).toBe(0.1)
    expect(videoUnitPrice({ ...model(1), name: 'grok-imagine-video-1.5' })).toBe(1)
    expect(videoUnitPrice({ ...model(1), name: 'provider/animation+fast' })).toBe(1)
    expect(videoQuote(group, { ...model(0.5), name: 'studio/clip-v3' }))
      .toEqual({ price: 8, seconds: 8, unit: 1 })
  })

  it('uses the 480p tier for eight seconds and respects the user and independent rates', () => {
    const film = model(2, [['720p', 9], ['480p', 0.125]])
    expect(videoQuote(group, film)).toEqual({ price: 2, seconds: 8, unit: 0.25 })
    expect(videoQuote({ ...group, video_rate_independent: true, video_rate_multiplier: 0.5 }, film))
      .toEqual({ price: 0.5, seconds: 8, unit: 0.0625 })
    expect(videoQuote({ ...group, user_rate_multiplier: undefined }, model(1, [['720p', 4]])))
      .toEqual({ price: 24, seconds: 8, unit: 3 })
    expect(videoQuote(group, model(1, [['480p', 0]]))).toEqual({ price: 0, seconds: 8, unit: 0 })
  })

  it('never borrows a different named tier, an incompatible tariff or a missing price', () => {
    expect(videoQuote(group, model(null, [['720p', 0.5]]))).toBeUndefined()
    expect(videoQuote(group, { ...model(1), pricing: null })).toBeUndefined()
    for (const name of ['', ' ', 'clip*', 'video\nname']) {
      expect(videoQuote(group, { ...model(1), name })).toBeUndefined()
    }
    const film = model(1)
    film.pricing!.billing_mode = 'per_request'
    expect(videoQuote(group, film)).toBeUndefined()
    for (const invalid of [-1, NaN, Infinity]) {
      expect(videoQuote(group, model(invalid))).toBeUndefined()
      expect(videoQuote({ ...group, user_rate_multiplier: invalid }, model(1))).toBeUndefined()
    }
  })
})
