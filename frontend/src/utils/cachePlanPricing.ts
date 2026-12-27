export interface CacheUsage {
  /** 普通输入，不含缓存读取和写入。 */
  input: number
  read: number
  write: number
  output: number
}

/** 同一币种下每百万 token 的各项单价。仅用量为零的写入或输出单价可为零。 */
export interface CachePrices {
  input: number
  read: number
  write: number
  output: number
}

export interface CachePlanParams {
  usage: CacheUsage
  prices: CachePrices
  upstreamMultiplier: number
  /** 当前有效售价倍率，已经包含时段调整。 */
  currentMultiplier: number
  targetPct: number
  marginPct: number
  includeWrites: boolean
  feePct: number
  extraCost: number
  peakFactor: number
}

export interface CacheQuote {
  /** 仅展示试算时沿用原账单分项。两个分组倍率均已除以高峰系数。 */
  original: { groupBreakEven: number; groupMultiplier: number; currentProfit: number }
  totalInput: number
  eligibleInput: number
  readPct: number
  coveragePct: number
  additionalTokens: number
  upstreamCost: number
  currentCharge: number
  baseCharge: number
  breakEven: number
  groupBreakEven: number
  targetMultiplier: number
  groupMultiplier: number
  projectedCharge: number
  profit: number
  achievedMarginPct: number
  changePct: number | null
}

export type CacheReductionMode = 'coverage' | 'customerPrice' | 'upstreamPrice'

export interface CacheReduction {
  targetPct: number
  coveragePct: number
  additionalTokens: number
  removedTokens: number
  readPrice: number
  beforeCharge: number
  afterCharge: number
  chargeDelta: number
  beforeCost: number
  afterCost: number
  costDelta: number
  beforeProfit: number
  afterProfit: number
  profitDelta: number
  profitDeltaPerMillion: number
  afterMarginPct: number | null
}

const zero = BigInt(0)
const hundred = BigInt(100)
const million = BigInt(1_000_000)
const ticks = BigInt(1000)

// 使用输入的十进制值做定点运算，避免提前取整或浮点误差造成多收一个倍率档位。
function fixedPoint(values: number[]) {
  const parts = values.map(value => {
    const [mantissa, exponent = '0'] = String(value).split('e')
    const [whole, fraction = ''] = mantissa.split('.')
    return { digits: BigInt(whole + fraction), places: fraction.length - Number(exponent) }
  })
  const scale = Math.max(0, ...parts.map(part => part.places))
  const power = (n: number) => BigInt(10) ** BigInt(n)
  return {
    unit: power(scale),
    amounts: parts.map(part => part.digits * power(scale - part.places)),
  }
}

function ceilDivide(numerator: bigint, denominator: bigint): bigint {
  return (numerator + denominator - BigInt(1)) / denominator
}

function ratio(numerator: bigint, denominator: bigint): number {
  // 先约分，同一金额和恰好达标的毛利率不应因中间精度不同产生偏差。
  let divisor = numerator < zero ? -numerator : numerator
  let remainder = denominator
  while (remainder !== zero) {
    const next = divisor % remainder
    divisor = remainder
    remainder = next
  }
  const result = Number(numerator / divisor) / Number(denominator / divisor)
  if (!Number.isFinite(result) || (result === 0 && numerator !== zero)) {
    throw new RangeError('Quote exceeds numeric precision')
  }
  return result
}

/**
 * 周期需追加的缓存价优惠量。允许空周期，真实读取已达标时无需补足。
 * @throws RangeError 两个用量须为非负安全整数，读取不能超过分母，覆盖率须为 0–100%。
 */
export function additionalCacheTokens(eligible: number, read: number, targetPct: number): number {
  if (!Number.isSafeInteger(eligible) || !Number.isSafeInteger(read) || read < 0 || read > eligible ||
      !Number.isFinite(targetPct) || targetPct < 0 || targetPct > 100) {
    throw new RangeError('Invalid cache coverage inputs')
  }
  const { unit, amounts: [target] } = fixedPoint([targetPct])
  const minimum = ceilDivide(BigInt(eligible) * target, hundred * unit)
  return Math.max(0, Number(minimum) - read)
}

// 报价和降幅对比共用相同的整 Token 分项、计价基数和中间精度。
function pricingBasis(params: CachePlanParams, effectiveMultiplier = 0, drop = 0) {
  if (!params) throw new RangeError('Missing quote inputs')
  const { usage, prices, upstreamMultiplier, currentMultiplier, targetPct, marginPct,
    includeWrites, feePct, extraCost, peakFactor } = params
  const fields = ['input', 'read', 'write', 'output'] as const
  for (const field of fields) {
    const count = usage?.[field]
    const price = prices?.[field]
    if (!Number.isSafeInteger(count) || count < 0) throw new RangeError('Invalid token count: ' + field)
    if (!Number.isFinite(price) || price < 0 || (price === 0 && (count > 0 || field === 'input' || field === 'read'))) {
      throw new RangeError('Invalid unit price: ' + field)
    }
  }
  const totalInput = usage.input + usage.read + usage.write
  const eligibleInput = includeWrites ? totalInput : totalInput - usage.write
  if (!Number.isSafeInteger(totalInput) || !eligibleInput || typeof includeWrites !== 'boolean') {
    throw new RangeError('Invalid eligible input')
  }
  const additionalTokens = additionalCacheTokens(eligibleInput, usage.read, targetPct)
  const factors = [upstreamMultiplier, currentMultiplier, marginPct, feePct, extraCost, peakFactor]
  if (factors.some(value => !Number.isFinite(value) || value < 0) || upstreamMultiplier === 0 ||
      peakFactor === 0) {
    throw new RangeError('Invalid multiplier, percentage or cost')
  }

  const { unit, amounts } = fixedPoint([...fields.map(field => prices[field]), ...factors, effectiveMultiplier, drop])
  const [inputPrice, readPrice, writePrice, outputPrice, upstream, current, margin, fee, extra, peak, sale, reduction] = amounts
  const full = hundred * unit
  if (fee + margin >= full) throw new RangeError('Fees and margin must total less than 100%')
  const eligible = BigInt(eligibleInput)
  const reads = BigInt(usage.read)
  const covered = reads + BigInt(additionalTokens)
  const writes = BigInt(usage.write) * writePrice
  const output = BigInt(usage.output) * outputPrice
  const original = BigInt(usage.input) * inputPrice + reads * readPrice + writes + output

  // 三个金额使用同一精度，计算中不对价格或费用提前取整。
  const moneyUnit = million * unit * full
  const cost = (original * upstream + extra * unit * million) * hundred
  const previous = original * current * hundred
  const base = (covered * readPrice + (eligible - covered) * inputPrice +
    output + (includeWrites ? zero : writes)) * full

  const net = full - fee
  return {
    unit, full, net, margin, peak, original, moneyUnit, cost, previous, base,
    totalInput, eligibleInput, additionalTokens, eligible, reads, covered,
    inputPrice, readPrice, upstream, sale, reduction,
  }
}

/**
 * 同价周期的模拟报价。覆盖比例只改变模拟基价，实际采购成本和现价始终使用原始分项。
 * 先汇总并补足到整数 token，再按同一用量反算报价。倍率向上取整到 0.001。
 * 手续费和利润率都以销售收入为分母。
 * @throws RangeError 用量不是非负安全整数、总输入溢出、无可覆盖输入、缺少有效单价，
 * 采购或峰值倍率非正、当前倍率或额外成本为负、覆盖率超出 0–100%、手续费率或毛利率
 * 为负或合计达到 100%、数值非有限或结果溢出。
 */
export function quoteCachePlan(params: CachePlanParams): CacheQuote {
  const { unit, full, net, margin, peak, original, moneyUnit, cost, previous, base,
    totalInput, eligibleInput, additionalTokens, eligible, reads, covered } = pricingBasis(params)
  const required = cost * full * ticks
  // 分组和有效售价都从未取整的基价反推。原计价沿用实际读写分项，不受模拟覆盖影响。
  function groupRate(charge: bigint, remaining: bigint) {
    const value = ceilDivide(required * unit, charge * remaining * peak)
    if (!Number.isSafeInteger(Number(value))) throw new RangeError('Multiplier exceeds numeric precision')
    return ratio(value, ticks)
  }
  const breakEven = ceilDivide(required, base * net)
  const targetTicks = ceilDivide(required, base * (net - margin))
  if (!Number.isSafeInteger(Number(targetTicks))) throw new RangeError('Multiplier exceeds numeric precision')
  const projected = base * targetTicks
  const profit = projected * net - cost * ticks * full
  return {
    original: {
      groupBreakEven: groupRate(original * full, net),
      groupMultiplier: groupRate(original * full, net - margin),
      currentProfit: ratio(previous * net - cost * full, moneyUnit * full),
    },
    totalInput,
    eligibleInput,
    readPct: ratio(reads * hundred, eligible),
    coveragePct: ratio(covered * hundred, eligible),
    additionalTokens,
    upstreamCost: ratio(cost, moneyUnit),
    currentCharge: ratio(previous, moneyUnit),
    baseCharge: ratio(base, moneyUnit),
    breakEven: ratio(breakEven, ticks),
    groupBreakEven: groupRate(base, net),
    targetMultiplier: ratio(targetTicks, ticks),
    groupMultiplier: groupRate(base, net - margin),
    projectedCharge: ratio(projected, moneyUnit * ticks),
    profit: ratio(profit, moneyUnit * ticks * full),
    achievedMarginPct: ratio(profit, projected * unit),
    changePct: previous === zero ? null : ratio((projected - previous * ticks) * hundred, previous * ticks),
  }
}

/**
 * 固定有效售价倍率，比较调整前后的覆盖价方案。覆盖降幅按百分点，读价降幅按百分比。
 * 售价调整作用于覆盖部分，采购价调整只作用于账单读取。差额均为调整后减调整前。
 * @throws RangeError 基准参数无效、模式未知、有效倍率为负或非有限、目标或降幅超过
 * 两位小数、降幅超出 0–100% 或覆盖降幅超过原目标。
 */
export function quoteCacheReduction(
  params: CachePlanParams, mode: CacheReductionMode, drop: number, effectiveMultiplier: number,
): CacheReduction {
  if (!['coverage', 'customerPrice', 'upstreamPrice'].includes(mode) ||
      !Number.isFinite(effectiveMultiplier) || effectiveMultiplier < 0 ||
      !Number.isFinite(drop) || drop < 0 || drop > 100 || Number(drop.toFixed(2)) !== drop) {
    throw new RangeError('Invalid reduction mode, amount or effective multiplier')
  }
  const { unit, full, net, moneyUnit, cost, base, eligibleInput, eligible, reads, covered, additionalTokens,
    inputPrice, readPrice, upstream, sale, reduction } = pricingBasis(params, effectiveMultiplier, drop)
  if (Number(params.targetPct.toFixed(2)) !== params.targetPct || (mode === 'coverage' && drop > params.targetPct)) {
    throw new RangeError('Invalid coverage target or reduction')
  }

  // 先按万分之一计数再相减，以免 0.30% 减去 0.01 个百分点时跨过整 Token 边界。
  const targetPct = mode === 'coverage'
    ? (Math.round(params.targetPct * 100) - Math.round(drop * 100)) / 100
    : params.targetPct
  const nextTokens = mode === 'coverage' ? additionalCacheTokens(eligibleInput, params.usage.read, targetPct) : additionalTokens
  const removedTokens = additionalTokens - nextTokens
  const nextReadPrice = mode === 'coverage' ? readPrice * full : readPrice * (full - reduction)

  // 直接计算变动分项，避免两个很大的浮点总额相减时丢失微小差额。
  const amountUnit = moneyUnit * unit
  const beforeCharge = base * sale
  const beforeCost = cost * unit
  let chargeDelta = zero
  let costDelta = zero
  if (mode === 'coverage') {
    chargeDelta = BigInt(removedTokens) * (inputPrice - readPrice) * full * sale
  } else if (mode === 'customerPrice') {
    chargeDelta = -covered * readPrice * reduction * sale
  } else {
    costDelta = -reads * readPrice * reduction * upstream
  }
  const afterCharge = beforeCharge + chargeDelta
  const profitUnit = amountUnit * full
  const beforeProfit = beforeCharge * net - beforeCost * full
  const profitDelta = chargeDelta * net - costDelta * full
  const afterProfit = beforeProfit + profitDelta
  return {
    targetPct,
    coveragePct: ratio((covered - BigInt(removedTokens)) * hundred, eligible),
    additionalTokens: nextTokens,
    removedTokens,
    readPrice: ratio(nextReadPrice, unit * full),
    beforeCharge: ratio(beforeCharge, amountUnit),
    afterCharge: ratio(afterCharge, amountUnit),
    chargeDelta: ratio(chargeDelta, amountUnit),
    beforeCost: ratio(beforeCost, amountUnit),
    afterCost: ratio(beforeCost + costDelta, amountUnit),
    costDelta: ratio(costDelta, amountUnit),
    beforeProfit: ratio(beforeProfit, profitUnit),
    afterProfit: ratio(afterProfit, profitUnit),
    profitDelta: ratio(profitDelta, profitUnit),
    profitDeltaPerMillion: ratio(profitDelta * million, profitUnit * eligible),
    afterMarginPct: afterCharge === zero ? null : ratio(afterProfit, afterCharge * unit),
  }
}
