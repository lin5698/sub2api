import type { CachePlan } from '@/api/admin/cachePlan'
import type { CacheUsage } from '@/utils/cachePlanPricing'

export interface CacheSample {
  usage: CacheUsage
  model: string
  source: 'manual' | 'history' | 'example' | 'synthetic'
  requests: number
}

export interface ModelTarget {
  name: string
  pct: number
}

export function exampleUsage(): CacheSample {
  return { model: '', source: 'example', requests: 1, usage: { input: 700000, read: 300000, write: 0, output: 0 } }
}

export function modelRows(plan: CachePlan) {
  return Object.entries(plan.model_targets).map(([name, pct]) => ({ name, pct }))
}

export function targetForModel(plan: CachePlan, model: string) {
  const key = model.trim().toLowerCase()
  return key ? Object.entries(plan.model_targets).find(([name]) => name.toLowerCase() === key)?.[1] : undefined
}

export function isPlanPercent(value: number) {
  return Number.isFinite(value) && value >= 0 && value <= 100 && Number(value.toFixed(2)) === value
}

export function invalidPlan(plan: CachePlan, rows: ModelTarget[]) {
  if (!Number.isFinite(plan.upstream_multiplier) || plan.upstream_multiplier <= 0 ||
    Number(plan.upstream_multiplier.toFixed(6)) !== plan.upstream_multiplier) return 'invalidUpstream'
  if (!isPlanPercent(plan.target_pct) || !isPlanPercent(plan.margin_pct) || plan.margin_pct >= 100) return 'invalidRates'
  if (!isPlanPercent(plan.loss_pct)) return 'invalidLoss'
  const names = new Set<string>()
  for (const row of rows) {
    const name = row.name.trim()
    if (!name || [...name].length > 255 || /\p{Cc}/u.test(name) || !isPlanPercent(row.pct)) return 'invalidModel'
    const key = name.toLowerCase()
    if (names.has(key)) return 'duplicateModel'
    names.add(key)
  }
  return null
}
