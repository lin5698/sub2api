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
  purchase_price?: string | null
  sale_price?: string | null
  usd_to_credits?: string | null
  samples: AuditSample[]
}

// Cost (10) × historical multiplier (4) × credits per USD (10) × price (10) / 10000.
const places = 38
const unit = BigInt(10) ** BigInt(places)
const priceUnit = unit * BigInt(10000)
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

// Only displayed ratios can be inexact. Always mark a nonzero remainder.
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

export function auditAccount(account: AuditAccount, bill: ReadonlyMap<string, string>, tolerance: number, buy?: string, sell?: string) {
  let estimate: bigint | null = zero, basis: bigint | null = zero
  let expected = zero, paid = zero, sales = zero
  let matched = 0, compared = 0, outliers = 0, missing = 0, duplicate = 0, noRate = 0, excluded = 0
  const conversion = account.usd_to_credits ? fixed(account.usd_to_credits) : null
  const purchasePrice = buy ? fixed(buy) : null
  const salePrice = sell ? fixed(sell) : null
  const threshold = BigInt(tolerance)
  const samples = account.samples.map(sample => {
    const base = fixed(sample.base)
    const rate = sample.rate === null ? null : fixed(sample.rate)
    // A zero USD base can represent a missing price. Only a recorded free rate proves zero cost.
    const creditBase = conversion !== null && conversion > zero && base > zero ? base * conversion / unit : null
    const cost = rate === zero ? zero : rate === null || creditBase === null ? null : creditBase * rate / unit
    estimate = estimate === null || cost === null ? null : estimate + cost
    const charged = fixed(sample.charged)
    const sale = salePrice === null ? null : charged * salePrice / priceUnit
    const delta = sale === null || cost === null || purchasePrice === null ? null : sale - cost * purchasePrice / priceUnit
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
      paid += fixed(debit)
      sales += charged
    }
    return {
      ...sample, base: base > zero ? sample.base : null, cost: cost === null ? null : format(cost), debit, outlier,
      estimatedProfit: delta === null ? null : format(delta),
      estimatedMargin: sale === null || delta === null ? null : ratio(delta * hundred, sale),
      difference: difference === null ? null : format(difference),
      limit: cost === null ? null : format(cost * threshold / hundred),
      deviation: difference === null || cost === null ? null : ratio(difference * hundred, cost)
    }
  })
  const local = fixed(account.rate)
  const different = account.declared !== null && abs(fixed(account.declared) - local) * hundred > local * threshold
  const comparable = matched > 0 && compared === matched
  const state = outliers ? 'anomaly' : different ? 'different' : comparable ? 'verified' : 'pending'
  const revenue = matched && salePrice !== null ? sales * salePrice / priceUnit : null
  const purchase = matched && purchasePrice !== null ? paid * purchasePrice / priceUnit : null
  const profit = revenue === null || purchase === null ? null : revenue - purchase
  return {
    account, samples, state, different, estimate: samples.length && estimate !== null ? format(estimate) : null,
    matched, compared, outliers, unmatched: bill.size - matched,
    excluded, missing, duplicate, noRate, actual: matched ? format(paid) : null, expected: comparable ? format(expected) : null,
    actualRate: basis === null ? null : ratio(paid, basis),
    deviation: comparable ? ratio((paid - expected) * hundred, expected) : null,
    revenue: revenue === null ? null : format(revenue), purchase: purchase === null ? null : format(purchase),
    profit: profit === null ? null : format(profit),
    margin: profit === null || revenue === null ? null : ratio(profit * hundred, revenue)
  }
}

export function summarizeAudit(rows: ReturnType<typeof auditAccount>[]) {
  const checked = rows.filter(row => row.matched > 0)
  function total(key: 'actual' | 'expected' | 'revenue' | 'purchase' | 'profit' | 'estimate') {
    const included = key === 'estimate' ? rows.filter(row => row.samples.length) : checked
    let sum = zero
    for (const row of included) {
      const value = row[key]
      if (value === null) return null
      sum += fixed(value)
    }
    return included.length ? format(sum) : null
  }
  const profit = total('profit')
  const revenue = total('revenue')
  return {
    estimate: total('estimate'), actual: total('actual'), expected: total('expected'), revenue, purchase: total('purchase'), profit,
    margin: profit === null || revenue === null ? null : ratio(fixed(profit) * hundred, fixed(revenue)),
    compared: checked.reduce((sum, row) => sum + row.compared, 0),
    matched: checked.reduce((sum, row) => sum + row.matched, 0),
    samples: rows.reduce((sum, row) => sum + row.samples.length, 0),
    alerts: rows.filter(row => row.different || row.outliers).length
  }
}
