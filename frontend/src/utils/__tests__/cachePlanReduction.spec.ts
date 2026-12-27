import { describe, expect, it } from 'vitest'
import { quoteCachePlan, quoteCacheReduction, type CacheReductionMode } from '../cachePlanPricing'

const sample = Object.freeze({
  usage: Object.freeze({ input: 700_000, read: 300_000, write: 0, output: 0 }),
  prices: Object.freeze({ input: 100, read: 10, write: 125, output: 500 }),
  upstreamMultiplier: 0.2, currentMultiplier: 0.3, peakFactor: 1,
  targetPct: 95, marginPct: 20, includeWrites: true, feePct: 0, extraCost: 0,
})

describe('quoteCacheReduction', () => {
  it('uses the covered-price baseline with a fixed effective rate, even during peak hours', () => {
    const params = { ...sample, peakFactor: 1.75 }
    const result = quoteCacheReduction(params, 'coverage', 5, 0.3)
    expect(result).toMatchObject({
      targetPct: 90, coveragePct: 90, additionalTokens: 600_000, removedTokens: 50_000, readPrice: 10,
      beforeCharge: 4.35, afterCharge: 5.7, chargeDelta: 1.35,
      beforeCost: 14.6, afterCost: 14.6, costDelta: 0,
      beforeProfit: -10.25, afterProfit: -8.9, profitDelta: 1.35, profitDeltaPerMillion: 1.35,
    })
    expect(result.afterMarginPct).toBeCloseTo(-156.140350877, 8)
    const suggested = quoteCacheReduction(params, 'coverage', 5, 1.259)
    expect(suggested).toMatchObject({
      beforeCharge: 18.2555, afterCharge: 23.921, beforeProfit: 3.6555, afterProfit: 9.321, profitDelta: 5.6655,
    })
    expect(suggested.afterMarginPct).toBeCloseTo(38.965762301, 8)
  })

  it('lowers only the customer price on reads plus top-up, or the upstream cost on recorded reads', () => {
    expect(quoteCacheReduction(sample, 'customerPrice', 10, 0.3)).toMatchObject({
      readPrice: 9, targetPct: 95, coveragePct: 95, additionalTokens: 650_000, removedTokens: 0,
      beforeCharge: 4.35, afterCharge: 4.065, chargeDelta: -0.285,
      beforeCost: 14.6, afterCost: 14.6, costDelta: 0, afterProfit: -10.535, profitDelta: -0.285,
    })
    expect(quoteCacheReduction(sample, 'upstreamPrice', 10, 0.3)).toMatchObject({
      readPrice: 9, targetPct: 95, coveragePct: 95, additionalTokens: 650_000, removedTokens: 0,
      beforeCharge: 4.35, afterCharge: 4.35, chargeDelta: 0,
      beforeCost: 14.6, afterCost: 14.54, costDelta: -0.06, afterProfit: -10.19, profitDelta: 0.06,
    })
  })

  it.each([
    { includeWrites: true, removed: 50_000, before: 5.85, after: 7.2, profit: -15.96, delta: 1.2825, customer: -0.27075 },
    { includeWrites: false, removed: 25_000, before: 22.425, after: 23.1, profit: -0.855, delta: 0.64125, customer: -0.135375 },
  ])('keeps output, fees and flat costs with includeWrites=$includeWrites', row => {
    const params = { ...sample, includeWrites: row.includeWrites, feePct: 5, extraCost: 2,
      usage: { input: 350_000, read: 150_000, write: 500_000, output: 10_000 } }
    expect(quoteCacheReduction(params, 'coverage', 5, 0.3)).toMatchObject({
      beforeCost: 22.8, afterCost: 22.8, beforeCharge: row.before, afterCharge: row.after,
      removedTokens: row.removed, afterProfit: row.profit, profitDelta: row.delta, profitDeltaPerMillion: 1.2825,
    })
    expect(quoteCacheReduction(params, 'customerPrice', 10, 0.3).profitDelta).toBe(row.customer)
    expect(quoteCacheReduction(params, 'upstreamPrice', 10, 0.3).profitDelta).toBe(0.03)
  })

  it('subtracts decimal points exactly and never removes recorded reads', () => {
    const params = { ...sample, targetPct: 7.01, usage: { input: 93, read: 7, write: 0, output: 0 } }
    expect(quoteCacheReduction(params, 'coverage', 0.01, 1)).toMatchObject({
      targetPct: 7, coveragePct: 7, removedTokens: 1, additionalTokens: 0, chargeDelta: 0.00009,
    })
    expect(quoteCacheReduction(params, 'coverage', 7.01, 1)).toMatchObject({
      targetPct: 0, coveragePct: 7, removedTokens: 1, additionalTokens: 0,
    })
    const exact = { ...sample, targetPct: 0.3, usage: { input: 10_000, read: 0, write: 0, output: 0 } }
    expect(quoteCacheReduction(exact, 'coverage', 0.01, 1)).toMatchObject({ targetPct: 0.29, additionalTokens: 29 })
    // Binary subtraction gives 0.010000000000000009, which would add a second token.
    expect(quoteCacheReduction({ ...exact, targetPct: 0.07 }, 'coverage', 0.06, 1)).toMatchObject({
      targetPct: 0.01, additionalTokens: 1, removedTokens: 6,
    })
  })

  it('can reduce a target without changing integer coverage and accepts prices above the input price', () => {
    const params = { ...sample, targetPct: 50, usage: { input: 3, read: 0, write: 0, output: 0 } }
    const tiny = quoteCacheReduction(params, 'coverage', 0.01, 1)
    expect(tiny).toMatchObject({ targetPct: 49.99, additionalTokens: 2, removedTokens: 0, profitDelta: 0, afterCharge: 0.00012 })
    expect(tiny.coveragePct).toBeCloseTo(66.66666667, 7)
    expect(quoteCacheReduction(params, 'upstreamPrice', 100, 1).costDelta).toBe(0)
    const premium = { ...sample, prices: { ...sample.prices, read: 120 } }
    expect(quoteCacheReduction(premium, 'coverage', 5, 0.3).profitDelta).toBe(-0.3)
  })

  it('accepts 100% cuts and zero effective revenue without an invented margin', () => {
    const params = { ...sample, usage: { input: 0, read: 1_000_000, write: 0, output: 0 } }
    expect(quoteCacheReduction(params, 'customerPrice', 100, 0.3)).toMatchObject({
      readPrice: 0, afterCharge: 0, afterCost: 2, afterProfit: -2, afterMarginPct: null,
    })
    expect(quoteCacheReduction(params, 'upstreamPrice', 100, 0.3)).toMatchObject({
      readPrice: 0, afterCharge: 3, afterCost: 0, afterProfit: 3, afterMarginPct: 100,
    })
    expect(quoteCacheReduction(sample, 'upstreamPrice', 10, 0)).toMatchObject({
      beforeCharge: 0, afterCharge: 0, afterProfit: -14.54, afterMarginPct: null, profitDelta: 0.06,
    })
  })

  it('preserves sub-cent deltas even when large displayed totals round to identical numbers', () => {
    const params = { ...sample, feePct: 5, targetPct: 100, usage: { input: 1, read: 1, write: 0, output: 10 ** 14 },
      prices: { ...sample.prices, read: 1e-8 } }
    const customer = quoteCacheReduction(params, 'customerPrice', 0.01, 0.3)
    expect(customer.beforeCharge).toBe(customer.afterCharge)
    expect(customer).toMatchObject({ readPrice: 9.999e-9, chargeDelta: -6e-19, profitDelta: -5.7e-19, profitDeltaPerMillion: -2.85e-13 })
    const upstream = quoteCacheReduction(params, 'upstreamPrice', 0.01, 0.3)
    expect(upstream.beforeCost).toBe(upstream.afterCost)
    expect(upstream).toMatchObject({ costDelta: -2e-19, profitDelta: 2e-19, profitDeltaPerMillion: 1e-13 })
  })

  it.each(['coverage', 'upstreamPrice', 'customerPrice'] as const)('preserves the current quote on zero drop in %s mode', mode => {
    const params = { ...sample, peakFactor: 1.25, extraCost: 0.45, feePct: 3.25,
      usage: { input: 366_839, read: 190_714, write: 272_249, output: 720 } }
    const quote = quoteCachePlan(params)
    const result = quoteCacheReduction(params, mode, 0, quote.targetMultiplier)
    expect(result).toMatchObject({
      additionalTokens: 597_598, removedTokens: 0, coveragePct: quote.coveragePct,
      beforeCharge: quote.projectedCharge, afterCharge: quote.projectedCharge,
      beforeCost: quote.upstreamCost, afterCost: quote.upstreamCost, beforeProfit: quote.profit, afterProfit: quote.profit,
      profitDelta: 0, profitDeltaPerMillion: 0, chargeDelta: 0, costDelta: 0, afterMarginPct: quote.achievedMarginPct,
    })
  })

  it.each([
    ['coverage', 95.01, 0.3], ['coverage', -1, 0.3], ['coverage', 0.001, 0.3], ['coverage', NaN, 0.3],
    ['customerPrice', 100.01, 0.3], ['customerPrice', 1.001, 0.3], ['upstreamPrice', -0.01, 0.3],
    ['upstreamPrice', Infinity, 0.3], ['coverage', 0, -0.001], ['coverage', 0, NaN], ['coverage', 0, Infinity],
    ['unsupported', 1, 0.3],
  ] as const)('rejects invalid scenario %s, drop %j, effective rate %j', (mode, drop, rate) => {
    expect(() => quoteCacheReduction(sample, mode as CacheReductionMode, drop, rate)).toThrow(RangeError)
  })

  it.each([
    { targetPct: 95.001 }, { targetPct: 0.001 }, { feePct: 80 }, { peakFactor: 0 }, { extraCost: -1 },
    { prices: { ...sample.prices, read: 0 } }, { usage: { ...sample.usage, input: -1 } },
  ])('rejects invalid baseline values %j', overrides => {
    expect(() => quoteCacheReduction({ ...sample, ...overrides }, 'customerPrice', 0, 0.3)).toThrow(RangeError)
  })
})
