<template>
  <article class="relative flex min-w-0 flex-col rounded-2xl border border-rule bg-surface p-5 shadow-sm transition-shadow hover:border-signal/50 hover:shadow-md focus-within:ring-2 focus-within:ring-signal">
    <div class="flex items-start gap-3">
      <span class="flex h-10 w-10 shrink-0 items-center justify-center rounded-xl" :style="{ color: accent, backgroundColor: `color-mix(in srgb, ${accent} 10%, transparent)` }">
        <PlatformIcon :platform="model.platform as GroupPlatform" size="lg" />
      </span>
      <div class="min-w-0 flex-1">
        <h3 class="font-mono text-[15px] font-semibold leading-5 [overflow-wrap:anywhere]">{{ model.name }}</h3>
        <p class="mt-1 text-xs text-ink-faint">{{ platformLabel(model.platform) }}</p>
      </div>
      <button
        type="button" class="relative z-10 -mr-2 -mt-2 flex h-11 w-11 shrink-0 items-center justify-center rounded-lg text-ink-faint hover:bg-paper-inset hover:text-signal"
        :aria-label="t('modelPlaza.copy', { name: model.name })" :title="t('modelPlaza.copy', { name: model.name })"
        @click="copyToClipboard(model.name)"
      >
        <Icon :name="copied ? 'check' : 'copy'" size="md" />
      </button>
    </div>
    <div class="mb-3 mt-5 flex flex-wrap items-center gap-x-2 gap-y-1 text-xs text-ink-faint [overflow-wrap:anywhere]">
      <span class="rounded-md bg-signal/10 px-2 py-1 font-medium text-signal">{{ pricingLabel }}</span>
      <GroupPricingStateBadge v-if="model.deepseek_pricing_state" :group="model" />
      <span v-if="mediaLabel" class="text-ink-soft">{{ mediaLabel }}</span>
      <span v-if="tiers.length && model.pricing?.billing_mode !== 'image'">· {{ tierLabel(tiers[0]) }}</span>
      <span v-if="model.time_pricing?.periods.length || group?.peak_rate_enabled">· {{ t('modelPlaza.standard') }}</span>
    </div>
    <dl v-if="hasTokenPrices && prices" class="grid grid-cols-3 gap-2">
      <div v-for="field in priceFields" :key="field.label">
        <dt>{{ t(field.label) }}</dt>
        <dd>{{ formatPrice(prices[field.key], 1_000_000) }}</dd>
      </div>
    </dl>
    <dl v-else-if="model.pricing?.billing_mode === 'image' && tiers.length" class="grid grid-cols-3 gap-2">
      <div v-for="tier in tiers" :key="tierLabel(tier)">
        <dt>{{ tierLabel(tier) }}</dt><dd>{{ formatPrice(tier.per_request_price, 1) }} <span class="text-xs font-normal text-ink-faint">{{ t(requestUnit(model).unit) }}</span></dd>
      </div>
    </dl>
    <p v-else-if="requestPrice != null" class="text-sm font-semibold tabular-nums">
      {{ formatPrice(requestPrice, 1) }}
      <span class="text-xs font-normal text-ink-faint">{{ t(requestUnit(model).unit) }}</span>
    </p>
    <dl v-if="imageFields.length" class="mt-3 grid grid-cols-2 gap-2">
      <div v-for="field in imageFields" :key="field.label">
        <dt>{{ t(field.label) }} · {{ t('modelPlaza.tokenUnit') }}</dt>
        <dd>{{ formatPrice(field.value, 1_000_000) }}</dd>
      </div>
    </dl>
    <div v-if="group && groups" class="mt-auto pt-4">
      <div class="flex items-center justify-between gap-2 border-t border-rule pt-3 text-xs">
        <div class="min-w-0 text-ink-soft">
          <p class="[overflow-wrap:anywhere]">{{ group.name }} <span class="ml-1 font-medium text-ink">{{ rate }}×</span></p>
          <p v-if="groups.length > 1" class="mt-1 text-ink-faint">{{ t('modelPlaza.moreGroups', { count: groups.length - 1 }) }}</p>
        </div>
        <button
          type="button" class="flex min-h-8 shrink-0 items-center gap-1 font-semibold text-signal after:absolute after:inset-0 after:rounded-xl"
          :aria-label="[detailsLabel, model.name, platformLabel(model.platform)].join(' · ')" aria-haspopup="dialog" @click="$emit('details')"
        >{{ detailsLabel }}<Icon name="chevronRight" size="xs" /></button>
      </div>
    </div>
  </article>
</template>

<script setup lang="ts">
import GroupPricingStateBadge from '@/components/user/GroupPricingStateBadge.vue'
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { ModelPlazaGroup, PlazaModel } from '@/api/modelPlaza'
import type { GroupPlatform } from '@/types'
import PlatformIcon from '@/components/common/PlatformIcon.vue'
import Icon from '@/components/icons/Icon.vue'
import { useClipboard } from '@/composables/useClipboard'
import { platformAccentColor, platformLabel } from '@/utils/platformColors'
import { formatCreditScaled, formatScaled } from '@/utils/pricing'
import { hasOpenAIWriteTiers, independentRate, mediaRates, requestIntervals, requestUnit, tierLabel, tokenIntervals } from './pricing'

const props = defineProps<{ groups?: ModelPlazaGroup[]; reference?: PlazaModel }>()
defineEmits<{ details: [] }>()
const { t } = useI18n()
const { copied, copyToClipboard } = useClipboard()
// 预览取同一个分组的整套标准时段价格，不拼接不同分组的最低单价。
const group = computed(() => props.groups?.[0])
const detailsLabel = computed(() => t((props.groups?.length ?? 0) > 1 ? 'modelPlaza.compareGroups' : 'modelPlaza.details'))
const model = computed(() => props.reference ?? group.value!.models[0])
const mediaLabel = computed(() => {
  const flags = props.groups?.map(g => g.models[0].media_capabilities)
  const audio = flags?.some(f => f?.audio || f?.audio_file)
  const video = flags?.some(f => f?.client_video || f?.hosted_video || f?.local_av || f?.local_seek)
  if (audio && video) return t('portal.understand')
  if (audio) return t('modelPlaza.audioUnderstanding')
  if (video) return t('modelPlaza.videoUnderstanding')
  return ''
})
const accent = computed(() => platformAccentColor(model.value.platform))
const rate = computed(() => group.value ? independentRate(model.value, mediaRates(group.value)) ?? group.value.user_rate_multiplier ?? group.value.rate_multiplier : 1)
const token = computed(() => model.value.pricing?.billing_mode === 'token')
const tiers = computed(() => token.value ? tokenIntervals(model.value) : requestIntervals(model.value))
const prices = computed(() => tiers.value[0] ?? model.value.pricing)
const requestPrice = computed(() => prices.value?.per_request_price)
const cacheField = computed(() => {
  const price = prices.value
  if (price?.cache_read_price == null) {
    if (price?.cache_write_price != null) {
      const label = hasOpenAIWriteTiers(model.value, price) ? 'modelPlaza.cacheWrite30m' : 'modelPlaza.cacheWrite'
      return { label, key: 'cache_write_price' } as const
    }
    if (price?.cache_write_12h_price != null) {
      return { label: 'availableChannels.pricing.cacheWrite12hPrice', key: 'cache_write_12h_price' } as const
    }
    if (price?.cache_write_1h_price != null) return { label: 'modelPlaza.cacheWriteHour', key: 'cache_write_1h_price' } as const
  }
  return { label: 'modelPlaza.cached', key: 'cache_read_price' } as const
})
const priceFields = computed(() => [
  { label: 'modelPlaza.table.input', key: 'input_price' },
  { label: 'modelPlaza.table.output', key: 'output_price' },
  cacheField.value
] as const)
const hasTokenPrices = computed(() => token.value && priceFields.value.some(field => prices.value?.[field.key] != null))
const imageFields = computed(() => props.reference ? [
  { label: 'availableChannels.pricing.imageInputPrice', value: model.value.pricing?.image_input_price },
  { label: 'availableChannels.pricing.imageOutputPrice', value: model.value.pricing?.image_output_price }
].filter(field => field.value != null) : [])
const pricingLabel = computed(() => {
  if (hasTokenPrices.value || (imageFields.value.length && requestPrice.value == null)) return t('modelPlaza.tokenUnit')
  if (requestPrice.value == null && !(model.value.pricing?.billing_mode === 'image' && tiers.value.length)) return t('modelPlaza.detail.noPricing')
  return t(requestUnit(model.value).label)
})

function formatPrice(value: number | null | undefined, scale: number) {
  if (value == null) return '—'
  return props.reference ? formatScaled(value, scale, 2, model.value.pricing?.currency)
    : formatCreditScaled(value * rate.value, scale, 2, model.value.pricing?.currency)
}
</script>

<style scoped>
dt { @apply text-xs text-ink-faint; }
dd { @apply mt-1 text-sm font-semibold tabular-nums [overflow-wrap:anywhere]; }
</style>
