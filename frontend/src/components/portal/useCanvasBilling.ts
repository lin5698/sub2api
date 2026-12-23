import { computed, ref, watch, type Ref } from 'vue'
import { quoteBatchImage } from '@/api/batchImage'
import type { PlazaModel } from '@/api/modelPlaza'
import type { CanvasGroup } from '@/api/mediaCanvas'
import { independentRate, mediaRates, requestIntervals } from '@/components/modelPlaza/pricing'
import { videoQuote } from '@/components/mediaCanvas/videoPricing'
import { planImages, sizes } from './generate'
import type { ImageSettings, Project, Shot } from './projects'

export type CanvasProps = {
  refreshDirect: (signal: AbortSignal) => Promise<boolean>
  keyId: number
  groupId?: number
  apiKey: string
  model: string
  limit: number
  busy: boolean
  platform: string
  batch: boolean
  video?: boolean
  linked?: boolean
  rememberBlank?: boolean
  hasBatch?: boolean
  subscription: boolean
  pricing?: { group: CanvasGroup; model: PlazaModel }
}

type Quote = { price: number; hold: number }
const validPrice = (n: unknown): n is number => typeof n === 'number' && Number.isFinite(n) && n >= 0

const sizeLabels = Object.keys(sizes) as ImageSettings['size'][]
export function pricedImageSizes(model: PlazaModel) {
  const tiers = requestIntervals(model)
  return sizeLabels.filter(label => (model.platform !== 'grok' || label === '1K') && validPrice(tiers.length
    ? tiers.find(tier => tier.tier_label === label)?.per_request_price
    : model.pricing?.per_request_price))
}

export function useCanvasBilling(props: CanvasProps, project: Ref<Project>, shot: Ref<Shot>, wallet: () => number) {
  const size = ref<ImageSettings['size']>('1K')
  const grok = computed(() => !props.batch && !props.video && props.pricing?.model.platform === 'grok')
  const availableSizes = computed(() => props.pricing && !props.batch && !props.video
    ? pricedImageSizes(props.pricing.model) : [])
  watch(availableSizes, list => {
    if (list.length && !list.includes(size.value)) size.value = list[0]
  }, { immediate: true })
  const imageSize = computed(() => grok.value || props.batch ? '1K' : size.value)
  const ratios = computed(() => {
    // A project may load before its key or the target platform of a composite model.
    if (!availableSizes.value.length) return []
    return props.platform === 'gemini'
      ? ['1:1', '3:2', '2:3', '16:9', '9:16', '4:3', '3:4']
      : Object.keys(sizes[imageSize.value])
  })
  const ratio = ref('1:1')
  watch(ratios, list => { if (list.length && !list.includes(ratio.value)) ratio.value = list[0] })
  const settings = computed<ImageSettings>(() => ({
    keyId: props.keyId, groupId: props.groupId, model: props.model, size: imageSize.value,
    ratio: grok.value || props.batch ? '1:1' : ratio.value
  }))
  const allShots = ref(false)
  const targets = computed(() =>
    (allShots.value && !props.video ? project.value.shots : [shot.value]).filter(s => s.prompt.trim())
  )
  const pending = computed(() => planImages(targets.value, settings.value))
  const repeat = computed(() => !props.batch && !props.video && !allShots.value && !pending.value.length && !!targets.value.length)
  const failures = computed(() => props.batch || props.video ? [] : pending.value.filter(item => item.run.failure || item.run.uncertain))
  const uncertain = computed(() => failures.value.filter(item => item.run.uncertain))
  const action = computed(() => {
    if (props.video) return 'generateVideo'
    if (props.batch) return 'submitBatch'
    if (repeat.value) return 'repeat'
    if (failures.value.length && failures.value.length === pending.value.length) return 'retry'
    return allShots.value ? 'pending' : 'submit'
  })
  const count = computed(() => {
    if (props.video) return targets.value.length
    if (props.batch || repeat.value) return targets.value.reduce((n, s) => n + s.output_count, 0)
    return pending.value.reduce((n, item) => n + item.count, 0)
  })
  const invalidRefs = computed(() => !props.video &&
    (props.batch || repeat.value ? targets.value : pending.value.map(item => item.target)).some(s =>
      s.reference_images.length > props.limit || s.reference_images.some(r => !r.data)
    )
  )
  const batchQuote = ref<Quote>()
  const quoteFailed = ref(false)
  // Wait until Vue has applied the key, group and model together before requesting a price.
  watch([() => props.apiKey, () => props.model, () => props.batch, () => props.keyId, () => props.groupId] as const, async ([key, model, batch], _, cleanup) => {
    batchQuote.value = undefined
    quoteFailed.value = false
    if (!batch || !key || !model) return
    const controller = new AbortController()
    cleanup(() => controller.abort())
    try {
      const result = await quoteBatchImage(key, model, controller.signal)
      if (controller.signal.aborted) return
      if (validPrice(result.price) && validPrice(result.hold)) batchQuote.value = result
      else quoteFailed.value = true
    } catch {
      if (!controller.signal.aborted) quoteFailed.value = true
    }
  }, { immediate: true })
  const quote = computed<Quote | undefined>(() => {
    if (props.batch) return batchQuote.value
    if (!props.pricing || props.pricing.model.name !== props.model) return
    const { model, group } = props.pricing
    if (props.video) {
      const video = videoQuote(group, model)
      return video && { price: video.price, hold: 0 }
    }
    const intervals = requestIntervals(model)
    const unit = intervals.length
      ? intervals.find(iv => iv.tier_label === imageSize.value)?.per_request_price
      : model.pricing?.per_request_price
    const rate = independentRate(model, mediaRates(group)) ?? group.user_rate_multiplier ?? group.rate_multiplier
    if (!validPrice(unit) || !validPrice(rate) || !Number.isFinite(unit * rate)) return
    return { price: unit * rate, hold: 0 }
  })
  const amounts = computed<{ balance?: number; estimate?: number; hold?: number; remaining?: number }>(() => {
    const estimate = quote.value && quote.value.price * count.value
    if (props.subscription && !props.batch) return { estimate }
    const balance = wallet()
    return { balance, estimate, ...(props.batch ? { hold: quote.value && quote.value.hold * count.value } : {}),
      remaining: estimate === undefined ? undefined : balance - estimate }
  })
  const insufficient = computed(() => {
    const { balance, hold, estimate } = amounts.value
    return balance !== undefined && balance < (hold ?? estimate ?? 0)
  })
  return { size, availableSizes, ratio, ratios, grok, allShots, settings, targets, pending, failures, uncertain, repeat, action,
    count, invalidRefs, quote, quoteFailed, amounts, insufficient }
}
