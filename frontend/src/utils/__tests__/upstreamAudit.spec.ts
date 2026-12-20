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
const run = (text: string, samples = account.samples, buy = '5000', sell = '10000') =>
  auditAccount({ ...account, samples }, parseBill(text), 5, buy, sell)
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
  it('balances fractional purchases and sales exactly, including page totals', () => {
    const items = [sample('R', '0.4', '1', '0.1'), sample('S', '0.4', '1', '0.7')]
    const flat = run('R\t0.4\nS\t0.4', items, '10000')
    expect(flat).toMatchObject({ revenue: '0.8', profit: '0', margin: '0' })
    const a = run('R\t0.4', items, '10000')
    const b = run('S\t0.4', items, '10000')
    expect(summarizeAudit([a, b])).toMatchObject({ profit: '0', margin: '0' })
    expect(run('R\t0.0000000001', items, '0.0000000001', '0').profit).toBe('-0.000000000000000000000001')
  })
  it('distinguishes estimates, declarations and actual debits', () => {
    expect(run('')).toMatchObject({ state: 'pending', actual: null, profit: null, estimate: '20.5', matched: 0 })
    const compare = (declared: string) => auditAccount({ ...account, declared }, new Map(), 5).state
    expect(compare('2.1')).toBe('pending')
    expect(compare('2.10000000000000000001')).toBe('different')
    expect(compare('1.89')).toBe('different')
  })
  it('uses historical rates and unique IDs, pricing matched credits per ten thousand', () => {
    const one = run('R\t4\r\nextra\t80')
    expect(one).toMatchObject({ matched: 1, expected: '4', actual: '4', actualRate: '0.5', unmatched: 1, revenue: '6', profit: '4' })
    const second = auditAccount({ ...account, id: 11 }, parseBill('S\t4'), 5, '10000', '10000')
    expect(summarizeAudit([one, second, run('')])).toMatchObject({
      matched: 2, samples: 9, profit: '3', actual: '8', expected: '8', margin: '33.333333333333333333…'
    })
    for (const incomplete of [auditAccount(account, parseBill('S\t4'), 5, '1'), auditAccount(account, parseBill('S\t4'), 5, undefined, '1')]) {
      expect(summarizeAudit([one, incomplete])).toMatchObject({ profit: null, margin: null })
    }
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
    expect(run('R\t4', account.samples, '0', '0')).toMatchObject({ profit: '0', margin: null })
  })
  it('converts the USD basis before comparison and prices recorded customer charges, even without a bill', () => {
    const a = { ...account, usd_to_credits: '3', samples: account.samples.slice(0, 2) }
    const row = auditAccount(a, parseBill('R\t9\nS\t15'), 5, '5000', '10000')
    expect(row).toMatchObject({ estimate: '24', expected: '24', actual: '24', compared: 2, outliers: 2,
      actualRate: '0.8', deviation: '0', revenue: '9', purchase: '12', profit: '-3', margin: '-33.333333333333333333…' })
    expect(row.samples[0]).toMatchObject({ cost: '12', limit: '0.6', difference: '-3', deviation: '-25',
      estimatedProfit: '0', estimatedMargin: '0', outlier: true })
    expect(auditAccount(a, new Map(), 5, '5000', '10000').samples[1]).toMatchObject({
      estimatedProfit: '-3', estimatedMargin: '-100', debit: null, outlier: null
    })
  })
  it.each([null, undefined, '0', '-1'])('keeps matched bill profit independent of unavailable conversion %s', usd_to_credits => {
    const row = auditAccount({ ...account, usd_to_credits }, parseBill('R\t4'), 5, '5000', '10000')
    expect(row).toMatchObject({ matched: 1, compared: 0, state: 'pending', expected: null, estimate: null,
      actual: '4', profit: '4', actualRate: null, deviation: null, outliers: 0 })
    expect(row.samples[0]).toMatchObject({ debit: '4', cost: null, limit: null, difference: null,
      deviation: null, outlier: null, estimatedProfit: null, estimatedMargin: null })
  })
  it('accepts an explicit free rate without a conversion or a positive basis', () => {
    const row = auditAccount({ ...account, usd_to_credits: null, samples: [sample('R', '0', '0')] },
      parseBill('R\t0.1'), 5, '0', '10000')
    expect(row).toMatchObject({ state: 'anomaly', expected: '0', actualRate: null, profit: '1', margin: '100' })
    expect(row.samples[0]).toMatchObject({ cost: '0', limit: '0', estimatedProfit: '1', estimatedMargin: '100' })
    expect(run('', account.samples, '0', '0').samples[0]).toMatchObject({ estimatedProfit: '0', estimatedMargin: null })
  })
  it('does not report partial matched expenses or a rate on a subset of matched requests', () => {
    const mixed = run('R\t4\nS\t5', [sample('R', '8', '0.5'), sample('S', '0', '2')])
    expect(mixed).toMatchObject({ state: 'pending', matched: 2, compared: 1, actual: '9', expected: null,
      estimate: null, actualRate: null, deviation: null, profit: '-2.5' })
    const other = auditAccount({ ...account, id: 11 }, parseBill('S\t4'), 5, '10000', '10000')
    expect(summarizeAudit([mixed, other])).toMatchObject({ matched: 3, compared: 2, actual: '13', expected: null,
      estimate: null, revenue: '5', purchase: '8.5', profit: '-3.5', margin: '-70' })
  })
  it('retains all 38 decimal places of an estimated purchase and a signed sub-unit profit', () => {
    const a = { ...account, usd_to_credits: '0.0000000001', samples: [sample('R', '0.0000000001', '0.0001')] }
    const row = auditAccount(a, parseBill('R\t0'), 5, '0.0000000001', '0')
    expect(row.samples[0]).toMatchObject({ cost: '0.000000000000000000000001', limit: '0.00000000000000000000000005',
      estimatedProfit: '-0.00000000000000000000000000000000000001', estimatedMargin: null })
    const loss = run('R\t0.0000000001', account.samples, '0.0000000001', '0')
    expect(summarizeAudit([loss]).profit).toBe('-0.000000000000000000000001')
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
