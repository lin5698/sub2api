import { describe, expect, it } from 'vitest'
import { additionalCacheTokens, quoteCachePlan, type CacheUsage } from '../cachePlanPricing'

const manual = Object.freeze({
  usage: Object.freeze({ input: 700_000, read: 300_000, write: 0, output: 0 }),
  prices: Object.freeze({ input: 100, read: 10, write: 125, output: 500 }),
  upstreamMultiplier: 0.2,
  currentMultiplier: 0.3,
  targetPct: 95,
  marginPct: 20,
  includeWrites: true,
  feePct: 0,
  extraCost: 0,
  peakFactor: 1,
})

// Three requests, including a cold start with 272,249 cache writes.
const period: CacheUsage = { input: 366_839, read: 190_714, write: 272_249, output: 720 }

describe('quoteCachePlan', () => {
  it('distinguishes unchanged billing from the potential cache discount even with writes', () => {
    const example = quoteCachePlan(manual)
    expect(example.original).toEqual({ groupBreakEven: 0.2, groupMultiplier: 0.25, currentProfit: 7.3 })
    expect(example.groupBreakEven).toBe(1.007)
    const original = { groupBreakEven: 0.2, groupMultiplier: 0.25, currentProfit: 7.2982165 }
    for (const includeWrites of [true, false]) {
      for (const targetPct of [0, 95, 100]) {
        expect(quoteCachePlan({ ...manual, usage: period, includeWrites, targetPct }).original).toEqual(original)
      }
    }
  })

  it('calculates both group floors before rounding, with fees, peak hours and a flat cost', () => {
    const q = quoteCachePlan({ ...manual, usage: { input: 1_000_000, read: 0, write: 0, output: 0 },
      feePct: 5, extraCost: 10, peakFactor: 1.25, currentMultiplier: 0.3, targetPct: 50 })
    expect(q.original).toEqual({ groupBreakEven: 0.253, groupMultiplier: 0.32, currentProfit: -1.5 })
    expect(q.groupBreakEven).toBe(0.46)
    expect(q.groupMultiplier).toBe(0.582)
    expect(quoteCachePlan({ ...manual, peakFactor: 1.25 }).groupBreakEven).toBe(0.806)
  })

  it('quotes the 30% read sample without mutating its inputs or rounding amounts to cents', () => {
    const result = quoteCachePlan(manual)
    expect(result).toMatchObject({
      totalInput: 1_000_000, eligibleInput: 1_000_000, readPct: 30, coveragePct: 95,
      additionalTokens: 650_000, baseCharge: 14.5, breakEven: 1.007,
      targetMultiplier: 1.259, groupMultiplier: 1.259,
    })
    expect(result.upstreamCost).toBeCloseTo(14.6, 12)
    expect(result.currentCharge).toBeCloseTo(21.9, 12)
    expect(result.projectedCharge).toBeCloseTo(18.2555, 12)
    expect(result.profit).toBeCloseTo(3.6555, 12)
    expect(result.achievedMarginPct).toBeCloseTo(20.0241023253, 9)
    expect(result.changePct).toBeCloseTo(-16.6415525114, 9)
  })

  it.each([
    { includeWrites: true, eligible: 829_802, pct: 22.9830730704, additional: 597_598,
      coveragePct: 95.0000120510676, base: 12.39212, breakEven: 1.178, target: 1.473, charge: 18.25359276 },
    { includeWrites: false, eligible: 557_553, pct: 34.2055374108, additional: 338_962,
      coveragePct: 95.00011658084523, base: 42.475585, breakEven: 0.344, target: 0.430, charge: 18.26450155 },
  ])('prices the same period with includeWrites=$includeWrites', (sample) => {
    const result = quoteCachePlan({ ...manual, usage: period, includeWrites: sample.includeWrites, currentMultiplier: 1 })
    expect(result).toMatchObject({
      totalInput: 829_802, eligibleInput: sample.eligible,
      additionalTokens: sample.additional, breakEven: sample.breakEven, targetMultiplier: sample.target,
    })
    expect(result.readPct).toBeCloseTo(sample.pct, 9)
    expect(result.coveragePct).toBeCloseTo(sample.coveragePct, 10)
    expect(result.upstreamCost).toBeCloseTo(14.596433, 12)
    expect(result.currentCharge).toBeCloseTo(72.982165, 12)
    expect(result.baseCharge).toBeCloseTo(sample.base, 12)
    expect(result.projectedCharge).toBeCloseTo(sample.charge, 12)
    expect(result.achievedMarginPct).toBeGreaterThanOrEqual(20)
  })

  it('exposes the cold-start loss even at a 1x sale multiplier on the proposed base', () => {
    const usage = { input: 2, read: 0, write: 272_249, output: 102 }
    const result = quoteCachePlan({ ...manual, usage })
    expect(result.baseCharge - result.upstreamCost).toBeCloseTo(-2.817875, 10)
    expect(result.breakEven).toBe(1.705)
    expect(result.targetMultiplier).toBe(2.131)
  })

  it('keeps already higher read coverage and avoids a second rounding before peak adjustment', () => {
    const above = quoteCachePlan({ ...manual, targetPct: 25 })
    expect(above).toMatchObject({ coveragePct: 30, additionalTokens: 0, baseCharge: 73, targetMultiplier: 0.25 })
    const peak = quoteCachePlan({ ...manual, peakFactor: 1.25 })
    expect(peak.groupMultiplier).toBe(1.007)
    expect(peak.projectedCharge).toBeCloseTo(18.2555, 12)
    expect(peak.currentCharge).toBeCloseTo(21.9, 12)
  })

  it('deducts the fee from gross sales and counts extra cost exactly once', () => {
    const usage = { input: 1_000_000, read: 0, write: 0, output: 0 }
    const result = quoteCachePlan({ ...manual, usage, feePct: 5, extraCost: 10, targetPct: 0, currentMultiplier: 0 })
    expect(result).toMatchObject({
      upstreamCost: 30, currentCharge: 0, changePct: null, breakEven: 0.316,
      targetMultiplier: 0.4, projectedCharge: 40, profit: 8, achievedMarginPct: 20,
    })
  })

  it('keeps a mathematically exact multiplier and zero profit on a one-token sale', () => {
    const usage = { input: 1, read: 0, write: 0, output: 0 }
    const result = quoteCachePlan({ ...manual, usage, upstreamMultiplier: 0.01, currentMultiplier: 0.01, marginPct: 0, targetPct: 0 })
    expect(result).toMatchObject({ breakEven: 0.01, targetMultiplier: 0.01, profit: 0, achievedMarginPct: 0, changePct: 0 })
    const above = quoteCachePlan({ ...manual, usage, upstreamMultiplier: 0.010000000001, marginPct: 0, targetPct: 0 })
    expect(above.targetMultiplier).toBe(0.011)
  })

  it('preserves exact margins at high price precision and identical current and projected totals', () => {
    const prices = { input: 10.00000000001, read: 1e-9, write: 1.55, output: 10.00000000003 }
    for (const n of [1, 2, 313]) {
      const usage = { input: 459 * n, read: 123 * n, write: 0, output: 2 * n }
      const result = quoteCachePlan({ ...manual, usage, prices, targetPct: 0, currentMultiplier: 0.25 })
      expect(result.achievedMarginPct).toBe(20)
      expect(result.projectedCharge).toBe(result.currentCharge)
      expect(result.changePct).toBe(0)
    }
  })

  it('uses the same whole-token coverage for the user preview, bill estimate and break-even rate', () => {
    const usage = { input: 1, read: 0, write: 0, output: 0 }
    const one = quoteCachePlan({ ...manual, usage, targetPct: 1 })
    expect(one).toMatchObject({ additionalTokens: 1, coveragePct: 100, baseCharge: 0.00001,
      upstreamCost: 0.00002, breakEven: 2, groupMultiplier: 2.5, achievedMarginPct: 20 })
    const three = quoteCachePlan({ ...manual, usage: { ...usage, input: 3 }, targetPct: 50 })
    expect(three.additionalTokens).toBe(2)
    expect(three.baseCharge).toBe(0.00012)
    expect(three.breakEven).toBe(0.5)
  })

  it('rounds the total shortfall once, including decimal percentages and very large periods', () => {
    const usage = { input: 93, read: 7, write: 0, output: 0 }
    expect(quoteCachePlan({ ...manual, usage, targetPct: 7 }).additionalTokens).toBe(0)
    expect(quoteCachePlan({ ...manual, usage, targetPct: 7.01 }).additionalTokens).toBe(1)
    expect(quoteCachePlan({ ...manual, usage, targetPct: 100 }).additionalTokens).toBe(93)
    const large = { ...usage, input: Number.MAX_SAFE_INTEGER, read: 0 }
    expect(quoteCachePlan({ ...manual, usage: large }).additionalTokens).toBe(8_556_839_292_003_942)
  })

  it.each([
    { targetPct: -1 }, { targetPct: 100.1 }, { marginPct: -1 }, { feePct: -1 },
    { marginPct: 98, feePct: 2 }, { marginPct: 100 }, { extraCost: -1 },
    { upstreamMultiplier: 0 }, { peakFactor: 0 }, { currentMultiplier: -0.1 },
    { feePct: NaN }, { peakFactor: Infinity }, { extraCost: Number.MAX_VALUE },
    { usage: { ...manual.usage, input: -1 } }, { usage: { ...manual.usage, read: 0.5 } },
    { usage: { ...manual.usage, write: Number.MAX_SAFE_INTEGER } },
    { usage: { input: 0, read: 0, write: 0, output: 50 } },
    { usage: { input: 0, read: 0, write: 1, output: 0 }, includeWrites: false },
    { prices: { ...manual.prices, input: Infinity } }, { prices: { ...manual.prices, read: 0 } },
    { prices: { ...manual.prices, output: -1 } }, { usage: period, prices: { ...manual.prices, write: 0 } },
  ])('rejects invalid or unquotable input %j', (overrides) => {
    expect(() => quoteCachePlan({ ...manual, ...overrides })).toThrow(RangeError)
  })
})

describe('additionalCacheTokens', () => {
  it.each([
    [0, 0, 95, 0], [100, 7, 7, 0], [100, 7, 7.01, 1], [100, 99, 95, 0],
    [829_802, 190_714, 95, 597_598], [557_553, 190_714, 95, 338_962],
    [Number.MAX_SAFE_INTEGER, 0, 95, 8_556_839_292_003_942],
  ])('returns the exact shortfall for %i eligible, %i reads at %f%%', (eligible, read, pct, expected) => {
    expect(additionalCacheTokens(eligible, read, pct)).toBe(expected)
  })

  it.each([
    [0, 1, 95], [1, -1, 95], [0.5, 0, 95], [1, 0.1, 95], [1, 0, 101], [1, 0, NaN],
  ])('rejects invalid counts or percentage (%j, %j, %j)', (eligible, read, pct) => {
    expect(() => additionalCacheTokens(eligible, read, pct)).toThrow(RangeError)
  })
})
