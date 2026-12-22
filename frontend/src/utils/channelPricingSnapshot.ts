import type { ModelDefaultPricing } from '@/api/admin/channels'
import type { PricingFormEntry } from '@/components/admin/channel/types'
import { createDefaultTimePricingForm, perTokenToMTok } from '@/components/admin/channel/types'
import { supplementIdentityMappings } from './channelModelMapping'

export function pricingModelNames(models: string[], mapping: Record<string, string>, source: string): string[] {
  if (source !== 'channel_mapped') return models
  const rules = Object.entries(mapping).sort(([a], [b]) => b.length - a.length)
  return models.map(model => {
    const key = model.toLowerCase()
    const exact = rules.find(([from]) => from.toLowerCase() === key)
    const wildcard = rules.find(([from]) => from.endsWith('*') && key.startsWith(from.slice(0, -1).toLowerCase()))
    return (exact || wildcard)?.[1].trim() || model
  })
}

export function emptyModelPricing(model: string): PricingFormEntry {
  return {
    models: [model], billing_mode: 'token',
    input_price: null, output_price: null, cache_write_price: null,
    cache_write_1h_price: null, cache_write_12h_price: null, cache_read_price: null,
    fast_multiplier: null, flex_multiplier: null, ultrafast_multiplier: null, reasoning_effort_multipliers: null,
    image_input_price: null, image_output_price: null, per_request_price: null,
    intervals: [], time_pricing: createDefaultTimePricingForm()
  }
}

export const tokenFields = ['input_price', 'output_price', 'cache_write_price', 'cache_write_1h_price',
  'cache_write_12h_price', 'cache_read_price'] as const

function hasAmount(value: number | string | null | undefined) {
  return value != null && value !== ''
}

export function customPricingReason(entry: PricingFormEntry, ignoreTokenIntervals = false) {
  if (entry.billing_mode !== 'token') return 'autoBlockedBilling'
  if ((!ignoreTokenIntervals && entry.intervals.length) || entry.time_pricing.periods.length) return 'autoBlockedRules'
  if ([entry.image_input_price, entry.image_output_price, entry.per_request_price].some(hasAmount)) return 'autoBlockedMedia'
  return null
}

export function followsDefault(entry: PricingFormEntry, ignoreTokenIntervals = false) {
  return entry.pricingMode !== 'manual' && !customPricingReason(entry, ignoreTokenIntervals) && entry.currency !== 'CNY' &&
    !tokenFields.some(field => hasAmount(entry[field]))
}

export function emptyManualDraft(entry: PricingFormEntry, ignoreTokenIntervals = false) {
  return entry.pricingMode === 'manual' && entry.models.length > 0 && !customPricingReason(entry, ignoreTokenIntervals) &&
    !tokenFields.some(field => hasAmount(entry[field]))
}

export function followDefault(entry: PricingFormEntry, price: ModelDefaultPricing): PricingFormEntry {
  const updated: PricingFormEntry = { ...entry, pricingMode: 'auto', currency: 'USD', nativePreview: price }
  for (const field of tokenFields) updated[field] = null
  return updated
}

// Fast/Flex/reasoning multipliers survive auto-fill. An explicit Ultra Fast
// multiplier or rate (including zero), manual CNY, tier or time rule protects
// the whole entry from replacement.
export function canAutoPrice(entry: PricingFormEntry): boolean {
  return !entry.pricingMode && followsDefault(entry) && !hasAmount(entry.ultrafast_multiplier)
}

export function uncoveredPricingModels(entries: PricingFormEntry[], models: string[]): string[] {
  const existing = Object.fromEntries(entries.flatMap(entry => entry.models.map(model => [model, model])))
  const result = supplementIdentityMappings(existing, models)
  return Object.keys(result.mapping).filter(model => !Object.prototype.hasOwnProperty.call(existing, model))
}

function validTokenRates(price: ModelDefaultPricing): boolean {
  if (!price.found || price.input_price == null || price.output_price == null) return false
  return [price.input_price, price.output_price, price.cache_write_price, price.cache_write_1h_price,
    price.cache_write_12h_price, price.cache_read_price, price.image_input_price, price.image_output_price]
    .every(value => value == null || (Number.isFinite(value) && value >= 0))
}

export function usablePriceSnapshot(price: ModelDefaultPricing | undefined): price is ModelDefaultPricing {
  if (!price || price.native_cny || price.snapshot_ready === false) return false
  if (price.currency === 'CNY' && (price.cache_write_price == null || price.cache_read_price == null)) return false
  return validTokenRates(price)
}

// A live card can quote tokens without a cache-write rate. Never freeze its current window.
export function usableNativePreview(price?: ModelDefaultPricing): boolean {
  return price?.native_cny === true && price.currency === 'CNY' && validTokenRates(price)
}

export function tokenRateFields(price: ModelDefaultPricing) {
  return {
    input_price: perTokenToMTok(price.input_price ?? null),
    output_price: perTokenToMTok(price.output_price ?? null),
    cache_write_price: perTokenToMTok(price.cache_write_price ?? null),
    cache_write_1h_price: perTokenToMTok(price.cache_write_1h_price ?? null),
    cache_write_12h_price: perTokenToMTok(price.cache_write_12h_price ?? null),
    cache_read_price: perTokenToMTok(price.cache_read_price ?? null),
  }
}

export function applyPriceSnapshot(entry: PricingFormEntry, price?: ModelDefaultPricing): PricingFormEntry | undefined {
  if (!canAutoPrice(entry)) return undefined
  if (usableNativePreview(price)) return { ...entry, nativePreview: price }
  if (!usablePriceSnapshot(price)) return undefined
  return {
    ...entry, nativePreview: undefined, currency: price.currency || 'USD',
    ...tokenRateFields(price),
    // Default image fields are non-nullable. A zero does not prove a free rate.
    image_input_price: perTokenToMTok(price.image_input_price || null),
    image_output_price: perTokenToMTok(price.image_output_price || null),
    reasoning_effort_multipliers: entry.reasoning_effort_multipliers ?? price.reasoning_effort_multipliers ?? null
  }
}

// Split multi-model entries so each model keeps its own rates and currency.
export function fillPricingSnapshots(entries: PricingFormEntry[], snapshots: Map<string, ModelDefaultPricing>) {
  let filled = 0
  let native = 0
  const missing: string[] = []
  const pricing = entries.flatMap(entry => {
    if (!canAutoPrice(entry)) return [entry]
    const resolved: PricingFormEntry[] = []
    const remaining: string[] = []
    for (const model of entry.models) {
      if (model.includes('*')) { remaining.push(model); continue }
      const updated = applyPriceSnapshot({ ...entry, models: [model] }, snapshots.get(model))
      if (!updated) { remaining.push(model); missing.push(model); continue }
      if (updated.nativePreview) native++
      else filled++
      resolved.push(updated)
    }
    if (remaining.length > 0 || entry.models.length === 0) resolved.push({ ...entry, nativePreview: undefined, models: remaining })
    return resolved
  })
  return { pricing, filled, native, missing }
}
