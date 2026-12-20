export interface AuditSample {
  request_id: string | null
  id_status: 'unique' | 'missing' | 'duplicate'
  model: string
  group: string
  base: string
  rate: string | null
  sale_rate: string
  charged: string
  at: string
}

export interface AuditAccount {
  id: number
  name: string
  platform: string
  groups: string[]
  rate: string
  declared: string | null
  usd_to_credits?: string | null
  samples: AuditSample[]
}

// Base (10) × historical rate (4) × upstream credits per USD (10) × tolerance / 100.
const places = 26
const unit = BigInt(10) ** BigInt(places)
const zero = BigInt(0)
const hundred = BigInt(100)
const abs = (n: bigint) => n < zero ? -n : n

function fixed(text: string) {
  const [whole, fraction = ''] = text.split('.')
  return BigInt(whole + fraction.padEnd(places, '0'))
}

function format(value: bigint, scale = places) {
  const digits = abs(value).toString().padStart(scale + 1, '0')
  const fraction = digits.slice(-scale).replace(/0+$/, '')
  return (value < zero ? '-' : '') + digits.slice(0, -scale) + (fraction ? `.${fraction}` : '')
}

// Division is truncated only for display. Always mark a nonzero remainder.
function ratio(n: bigint, d: bigint) {
  if (d === zero) return null
  const scaled = n * BigInt(10) ** BigInt(18)
  const result = format(scaled / d, 18)
  return scaled % d === zero ? result : `${n < zero && result === '0' ? '-' : ''}${result}…`
}

export function validAmount(value: string) {
  return /^\d{1,10}(?:\.\d{1,10})?$/.test(value)
}

export function parseBill(text: string) {
  const amounts = new Map<string, string>()
  for (const [index, line] of text.split(/\r?\n/).entries()) {
    if (!line.trim()) continue
    const cells = line.split('\t').map(cell => cell.trim())
    const [id, amount] = cells
    if (cells.length !== 2 || !id || amounts.has(id) || !validAmount(amount)) {
      throw new SyntaxError(String(index + 1))
    }
    amounts.set(id, amount)
  }
  return amounts
}

// A bill can contain thirds of a Credit. Keep the exact fraction through aggregation.
function billAmounts(matched: number, charged: bigint, numerator: bigint, denominator: bigint | null) {
  const revenue = matched ? format(charged) : null
  if (!matched || denominator === null) return { revenue, purchase: null, profit: null, margin: null }
  const difference = charged * denominator - numerator * unit
  return {
    revenue, purchase: ratio(numerator, denominator), profit: ratio(difference, unit * denominator),
    margin: ratio(difference * hundred, charged * denominator)
  }
}

export function auditAccount(account: AuditAccount, bill: ReadonlyMap<string, string>, tolerance: number) {
  let estimate: bigint | null = zero, basis: bigint | null = zero
  let expected = zero, paid = zero, sales = zero
  let matched = 0, compared = 0, outliers = 0, missing = 0, duplicate = 0, noRate = 0, excluded = 0
  let missingConversion = 0
  const factor = account.usd_to_credits ? fixed(account.usd_to_credits) : zero
  const conversion = factor > zero ? factor : null
  const threshold = BigInt(tolerance)
  const samples = account.samples.map(sample => {
    const base = fixed(sample.base)
    const rate = sample.rate === null ? null : fixed(sample.rate)
    // A zero USD base can represent a missing price. Only a recorded free rate proves zero cost.
    const estimatedCost = rate === zero ? zero : rate === null || base <= zero ? null : base * rate / unit
    estimate = estimate === null || estimatedCost === null ? null : estimate + estimatedCost
    const charged = fixed(sample.charged)
    const delta = estimatedCost === null ? null : charged - estimatedCost
    const creditBase = conversion !== null && base > zero ? base * conversion / unit : null
    const cost = rate === zero ? zero : rate === null || creditBase === null ? null : creditBase * rate / unit
    if (sample.id_status === 'missing') missing++
    if (sample.id_status === 'duplicate') duplicate++
    if (sample.rate === null) noRate++
    const eligible = sample.id_status === 'unique' && sample.rate !== null && sample.request_id
    if (!eligible) excluded++
    const debit = eligible ? bill.get(eligible) ?? null : null
    const difference = debit === null || cost === null ? null : fixed(debit) - cost
    const outlier = difference === null || cost === null ? null : abs(difference) * hundred > cost * threshold
    if (debit !== null) {
      matched++
      if (outlier) outliers++
      if (cost !== null) {
        compared++
        expected += cost
      }
      basis = basis === null || creditBase === null ? null : basis + creditBase
      const amount = fixed(debit)
      if (amount !== zero && conversion === null) missingConversion++
      paid += amount
      sales += charged
    }
    return {
      ...sample, base: base > zero ? sample.base : null, cost: cost === null ? null : format(cost), debit, outlier,
      estimatedProfit: delta === null ? null : format(delta),
      estimatedMargin: delta === null ? null : ratio(delta * hundred, charged),
      difference: difference === null ? null : format(difference),
      limit: cost === null ? null : format(cost * threshold / hundred),
      deviation: difference === null || cost === null ? null : ratio(difference * hundred, cost)
    }
  })
  const local = fixed(account.rate)
  const different = account.declared !== null && abs(fixed(account.declared) - local) * hundred > local * threshold
  const comparable = matched > 0 && compared === matched
  const state = outliers ? 'anomaly' : different ? 'different' : comparable ? 'verified' : 'pending'
  const denominator = paid === zero ? unit : conversion
  return {
    account, samples, state, different, estimate: samples.length && estimate !== null ? format(estimate) : null,
    matched, compared, outliers, unmatched: bill.size - matched,
    excluded, missing, duplicate, noRate, actual: matched ? format(paid) : null, expected: comparable ? format(expected) : null,
    actualRate: basis === null ? null : ratio(paid, basis),
    deviation: comparable ? ratio((paid - expected) * hundred, expected) : null,
    missingConversion, billed: { charged: sales, numerator: paid, denominator },
    ...billAmounts(matched, sales, paid, denominator)
  }
}

export function summarizeAudit(rows: ReturnType<typeof auditAccount>[]) {
  const checked = rows.filter(row => row.matched > 0)
  const matched = checked.reduce((sum, row) => sum + row.matched, 0)
  const missingConversion = checked.reduce((sum, row) => sum + row.missingConversion, 0)
  const charged = checked.reduce((sum, row) => sum + row.billed.charged, zero)
  let numerator = zero, denominator = BigInt(1)
  for (const { billed } of checked) {
    if (billed.denominator === null) break
    // Use the least common denominator so repeated factors do not grow the fraction.
    let a = denominator, b = billed.denominator
    while (b !== zero) [a, b] = [b, a % b]
    numerator = numerator * (billed.denominator / a) + billed.numerator * (denominator / a)
    denominator *= billed.denominator / a
  }
  return {
    ...billAmounts(matched, charged, numerator, missingConversion ? null : denominator),
    matched, missingConversion,
    compared: checked.reduce((sum, row) => sum + row.compared, 0),
    samples: rows.reduce((sum, row) => sum + row.samples.length, 0),
    alerts: rows.filter(row => row.different || row.outliers).length
  }
}
