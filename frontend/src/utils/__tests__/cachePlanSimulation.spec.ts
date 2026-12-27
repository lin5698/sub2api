import { describe, expect, it } from 'vitest'
import { simulateCachePlan } from '../cachePlanSimulation'

const scenario = { requests: 5, averageInput: 100, reusablePct: 80, severityPct: 100, lossPct: 25 }

describe('simulateCachePlan', () => {
  it('weights unequal inputs, excludes the cold start from events and restores the prefix after a full loss', () => {
    const result = simulateCachePlan(scenario)!
    expect(result.rows.map(row => row.input)).toEqual([90, 95, 100, 105, 110])
    expect(result.rows.map(row => row.reused)).toEqual([0, 76, 0, 84, 88])
    expect(result.rows.map(row => row.stage)).toEqual(['cold', 'warm', 'interrupted', 'recovered', 'warm'])
    expect(result).toMatchObject({ input: 500, reused: 248, lost: 80, interruptions: 1, recoveries: 1 })
    expect(result.rate).toBeCloseTo(49.6)
    expect(result.ceiling).toBeCloseTo(65.6)
    expect(result.rows[2].cumulativeRate).toBeCloseTo(26.6666667)
  })

  it('applies partial loss to the reusable prefix only', () => {
    const result = simulateCachePlan({ ...scenario, severityPct: 25 })!
    expect(result.rows[2]).toMatchObject({ input: 100, reused: 60, lost: 20 })
    expect(result).toMatchObject({ reused: 308, lost: 20, recoveries: 1 })
    expect(result.rate).toBeCloseTo(61.6)
    expect(result.ceiling).toBeCloseTo(65.6)
  })

  it('limits even a 100% reusable request to the previous input and rounds event counts on follow-up requests', () => {
    const short = { ...scenario, requests: 2, reusablePct: 100 }
    expect(simulateCachePlan(short)).toMatchObject({ input: 200, reused: 90, interruptions: 0, ceiling: 45 })
    expect(simulateCachePlan({ ...short, lossPct: 50 })).toMatchObject({
      input: 200, reused: 0, interruptions: 1, recoveries: 0, lost: 90, ceiling: 45
    })
  })

  it('never counts cold starts or invents recovery between consecutive losses', () => {
    expect(simulateCachePlan({ ...scenario, requests: 1, lossPct: 100 })).toMatchObject({
      input: 100, reused: 0, lost: 0, interruptions: 0, recoveries: 0, rate: 0, ceiling: 0
    })
    expect(simulateCachePlan({ ...scenario, lossPct: 100 })).toMatchObject({
      reused: 0, lost: 328, interruptions: 4, recoveries: 0
    })
    expect(simulateCachePlan({ ...scenario, reusablePct: 0 })).toMatchObject({
      reused: 0, lost: 0, recoveries: 0, ceiling: 0
    })
  })

  it('preserves the requested mean and produces a reproducible 50-request example', () => {
    const options = { ...scenario, requests: 50, averageInput: 200000, reusablePct: 99, lossPct: 2 }
    const result = simulateCachePlan(options)!
    expect(result).toMatchObject({ input: 10000000, interruptions: 1, recoveries: 1 })
    expect(result.rate).toBeCloseTo(95.23, 2)
    expect(simulateCachePlan(options)).toEqual(result)
  })

  it.each([{ requests: 0 }, { requests: 1001 }, { averageInput: 0.5 }, { averageInput: NaN },
    { reusablePct: 101 }, { severityPct: 0 }, { lossPct: -1 }, { lossPct: Infinity }])(
    'rejects invalid input %o before allocating the scenario',
    invalid => expect(simulateCachePlan({ ...scenario, ...invalid })).toBeNull()
  )
})
