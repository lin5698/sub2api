import type { ModelPlazaGroup, PlazaModel } from '@/api/modelPlaza'
import { BILLING_MODE_VIDEO } from '@/constants/channel'
import { isMediaModelId, videoDefaults } from './models'

export function videoUnitPrice(model: PlazaModel): number | undefined {
  const { pricing } = model
  if (pricing?.billing_mode !== BILLING_MODE_VIDEO || !isMediaModelId(model.name)) return
  // Match calculatePerRequestCost: use the named tier or an explicit default only.
  const tier = pricing.intervals?.find(i => i.tier_label === videoDefaults.resolution)
  const base = tier?.per_request_price ?? pricing.per_request_price
  if (base != null && Number.isFinite(base) && base >= 0) return base
}

/** Estimate for a single clip, using the group's published per-second tariff. */
export function videoQuote(group: Pick<ModelPlazaGroup, 'video_rate_independent' | 'video_rate_multiplier' | 'rate_multiplier' | 'user_rate_multiplier'>, model: PlazaModel) {
  const base = videoUnitPrice(model)
  const rate = group.video_rate_independent
    ? group.video_rate_multiplier
    : group.user_rate_multiplier ?? group.rate_multiplier
  if (base == null || !Number.isFinite(rate) || rate < 0) return
  const unit = base * rate
  const seconds = videoDefaults.duration
  const price = unit * seconds
  if (Number.isFinite(price)) return { price, seconds, unit }
}
