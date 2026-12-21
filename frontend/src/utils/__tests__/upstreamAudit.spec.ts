import { describe, expect, it } from 'vitest'
import { auditAccount, parseBill, summarizeAudit, type AuditAccount, type AuditSample } from '../upstreamAudit'

function sample(request_id: string | null, base: string, rate: string | null, charged = '1'): AuditSample {
  return { request_id, id_status: request_id ? 'unique' : 'missing', base, rate, charged, sale_rate: '7',
    model: 'M', group: 'G', at: '2026-12-13T00:00:00Z' }
}

const account: AuditAccount = {
  id: 10, name: 'Alpha', platform: 'openai', groups: ['G'], rate: '2', declared: null, usd_to_credits: '1',
  samples: [sample('R', '8', '0.5', '6'), sample('S', '2', '2', '3'), sample(null, '50', '0.25', '90')]
}
const run = (text: string, samples = account.samples, usd_to_credits: string | null = '1') =>
  auditAccount({ ...account, samples, usd_to_credits }, parseBill(text), 5)
const single = (amount: string, base = '1', rate = '1') => run(`R\t${amount}`, [sample('R', base, rate)])

describe('upstream rate audit', () => {
  it('preserves the last decimal place on large debits above the threshold', () => {
    const row = single('1050000.0000000001', '1000000')
    expect(row).toMatchObject({ state: 'anomaly', actual: '1050000.0000000001', deviation: '5.00000000000001' })
    expect(row.samples[0]).toMatchObject({ difference: '50000.0000000001', limit: '50000', outlier: true })
  })
  it('explains a tiny excess without rounding the amount to the boundary', () => {
    expect(single('1.0500000001')).toMatchObject({ state: 'anomaly', actual: '1.0500000001', deviation: '5.00000001' })
    expect(single('1.05')).toMatchObject({ state: 'verified', deviation: '5' })
  })
  it('balances fractional charges and debits exactly, including page totals', () => {
    const items = [sample('R', '0.4', '1', '0.1'), sample('S', '0.4', '1', '0.7')]
    const flat = run('R\t0.4\nS\t0.4', items)
    expect(flat).toMatchObject({ revenue: '0.8', profit: '0', margin: '0' })
    const a = run('R\t0.4', items)
    const b = run('S\t0.4', items)
    expect(summarizeAudit([a, b])).toMatchObject({ profit: '0', margin: '0' })
  })
  it('adds exact conversions before displaying repeating decimals', () => {
    const rows = ['3', '6', '2'].map((usd_to_credits, id) => auditAccount(
      { ...account, id, usd_to_credits, samples: [sample('R', '1', '1')] }, parseBill('R\t1'), 5))
    expect(rows[0].purchase).toBe('0.333333333333333333…')
    expect(summarizeAudit(rows)).toMatchObject({ matched: 3, revenue: '3', purchase: '1', profit: '2', margin: '66.666666666666666666…' })
  })
  it('distinguishes estimates, declarations and actual debits', () => {
    expect(run('')).toMatchObject({ state: 'pending', actual: null, profit: null, estimate: '20.5', matched: 0 })
    const compare = (declared: string) => auditAccount({ ...account, declared }, new Map(), 5).state
    expect(compare('2.1')).toBe('pending')
    expect(compare('2.10000000000000000001')).toBe('different')
    expect(compare('1.89')).toBe('different')
  })
  it('uses historical rates and unique IDs and combines only converted costs', () => {
    const one = run('R\t4\r\nextra\t80')
    expect(one).toMatchObject({ matched: 1, expected: '4', actual: '4', actualRate: '0.5', unmatched: 1, revenue: '6', profit: '2' })
    const second = auditAccount({ ...account, id: 11, usd_to_credits: '2' }, parseBill('S\t4'), 5)
    const totals = summarizeAudit([one, second, run('')])
    expect(totals).toMatchObject({ matched: 2, samples: 9, revenue: '9', purchase: '6', profit: '3', margin: '33.333333333333333333…' })
    expect(totals).not.toHaveProperty('actual')
    expect(totals).not.toHaveProperty('expected')
    const incomplete = run('S\t4\nR\t0', account.samples, null)
    expect(summarizeAudit([one, incomplete])).toMatchObject({ matched: 3, missingConversion: 1, purchase: null, profit: null, margin: null })
  })
  it('excludes missing snapshots, missing IDs and duplicates even outside the returned window', () => {
    const row = run('R\t4\nS\t40', [sample('R', '8', null), { ...sample('S', '2', '2'), id_status: 'duplicate' }, sample(null, '3', '1')])
    expect(row).toMatchObject({ state: 'pending', estimate: null, matched: 0, unmatched: 2, missing: 1, duplicate: 1,
      noRate: 1, excluded: 3, actual: null, expected: null, profit: null, outliers: 0 })
    expect(row.samples[0]).toMatchObject({ cost: null, rate: null, debit: null, estimatedProfit: null, estimatedMargin: null })
    expect(row.samples[1].debit).toBeNull()
  })
  it('does not offset opposing outliers and weights the rate by the matched basis', () => {
    expect(run('R\t3\nS\t5')).toMatchObject({ deviation: '0', actualRate: '0.8', outliers: 2, state: 'anomaly' })
  })
  it('treats zero as real input and leaves ratios undefined for zero denominators', () => {
    expect(single('0.1', '2', '0')).toMatchObject({ state: 'anomaly', deviation: null })
    expect(single('0', '0')).toMatchObject({ state: 'pending', expected: null, actual: '0', actualRate: null })
    expect(single('0', '0.0000000000').samples[0].base).toBeNull()
    expect(run('R\t0', [sample('R', '4', '1', '0')], null)).toMatchObject({ purchase: '0', profit: '0', margin: null })
  })
  it('uses the upstream factor only for bill comparison, never for site estimates', () => {
    const a = { ...account, usd_to_credits: '3', samples: account.samples.slice(0, 2) }
    const row = auditAccount(a, parseBill('R\t9\nS\t15'), 5)
    expect(row).toMatchObject({ estimate: '8', expected: '24', actual: '24', compared: 2, outliers: 2,
      actualRate: '0.8', deviation: '0', revenue: '9', purchase: '8', profit: '1', margin: '11.111111111111111111…' })
    expect(row.samples[0]).toMatchObject({ cost: '12', limit: '0.6', difference: '-3', deviation: '-25',
      estimatedProfit: '2', estimatedMargin: '33.333333333333333333…', outlier: true })
    expect(auditAccount(a, new Map(), 5).samples[1]).toMatchObject({
      estimatedProfit: '-1', estimatedMargin: '-33.333333333333333333…', debit: null, outlier: null
    })
  })
  it.each([null, undefined, '0', '-1'])('keeps estimates but does not guess the conversion %s', usd_to_credits => {
    const row = auditAccount({ ...account, usd_to_credits }, parseBill('R\t4'), 5)
    expect(row).toMatchObject({ matched: 1, compared: 0, state: 'pending', expected: null, estimate: '20.5',
      actual: '4', profit: null, purchase: null, actualRate: null, deviation: null, outliers: 0 })
    expect(row.samples[0]).toMatchObject({ debit: '4', cost: null, limit: null, difference: null,
      deviation: null, outlier: null, estimatedProfit: '2', estimatedMargin: '33.333333333333333333…' })
  })
  it('distinguishes an explicitly free rate from the actual bill without a conversion', () => {
    const free = [sample('R', '0', '0')]
    const row = run('R\t0.1', free, null)
    expect(row).toMatchObject({ state: 'anomaly', expected: '0', actualRate: null, profit: null, margin: null })
    expect(row.samples[0]).toMatchObject({ cost: '0', limit: '0', estimatedProfit: '1', estimatedMargin: '100' })
    expect(run('R\t0', free, null)).toMatchObject({ purchase: '0', profit: '1', margin: '100', missingConversion: 0 })
  })
  it('does not report partial expected costs or rates when a matched base is unknown', () => {
    const mixed = run('R\t4\nS\t5', [sample('R', '8', '0.5'), sample('S', '0', '2')])
    expect(mixed).toMatchObject({ state: 'pending', matched: 2, compared: 1, actual: '9', expected: null,
      estimate: null, actualRate: null, deviation: null, profit: '-7' })
    const other = auditAccount({ ...account, id: 11 }, parseBill('S\t4'), 5)
    expect(summarizeAudit([mixed, other])).toMatchObject({ matched: 3, compared: 2,
      revenue: '5', purchase: '13', profit: '-8', margin: '-160' })
  })
  it('keeps precise base × rate and debit thresholds for tiny costs', () => {
    const a = { ...account, usd_to_credits: '0.0000000001', samples: [sample('R', '0.0000000001', '0.0001', '0.0000000001')] }
    const row = auditAccount(a, parseBill('R\t0'), 5)
    expect(row.samples[0]).toMatchObject({ cost: '0.000000000000000000000001', limit: '0.00000000000000000000000005',
      estimatedProfit: '0.00000000009999', estimatedMargin: '99.99' })
    expect(row.purchase).toBe('0')
  })
  it('preserves full product precision at both strict tolerance boundaries', () => {
    expect(['0.285', '0.315', '0.3150000001', '0.2849999999'].map(n => single(n, '1', '0.3').outliers)).toEqual([0, 0, 1, 1])
    expect(single('0', '0.0000000001', '0.0001')).toMatchObject({ expected: '0.00000000000001', state: 'anomaly' })
  })
  it('reports the original duplicate line including blank lines', () => {
    expect(() => parseBill('R\t4\n\n R \t5')).toThrow(/^3$/)
  })
  it.each(['R\t', 'R\t-1', 'R\tNaN', 'R\t1e9', 'R\t0x10', 'R\t10\t4', '\t2', 'R\t10000000000', 'R\t0.00000000001'])('rejects invalid line %s', text => {
    expect(() => parseBill(text)).toThrow(SyntaxError)
  })
})
