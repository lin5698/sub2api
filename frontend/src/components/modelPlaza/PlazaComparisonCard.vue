<template>
  <article class="comparison-card" :class="status" :aria-label="group.name">
    <header class="mb-4 flex items-center gap-2">
      <PlatformIcon :platform="model.platform as GroupPlatform" size="lg" aria-hidden="true" />
      <h4 class="text-base font-semibold leading-snug">{{ group.name }}</h4>
      <span v-if="status" class="health">{{ t(status === 'partial' ? 'channelMonitorV2.partialCoverage' : 'channelMonitorV2.detail.' + status) }}</span>
    </header>
    <p v-if="!priced" class="quote text-center">{{ t('modelPlaza.detail.noPricing') }}</p>
    <div v-else-if="!token" class="quote">
      <p>{{ t(unit.label) }}<template v-if="tiers.length"> · {{ tierLabel(tiers[0]) }}</template></p>
      <p class="mt-2"><strong class="amount">{{ paid(prices?.per_request_price) }}</strong> {{ t(unit.unit) }}</p>
    </div>
    <div v-else-if="available && comparison.estimates !== 'idle'" class="quote">
      <div class="flex flex-wrap items-baseline justify-between gap-x-1">
        <span>{{ t('modelPlaza.compare.estimate') }}</span>
        <span v-if="quote?.price_per_million != null" class="text-xs">{{ t('modelPlaza.compare.reference') }}</span>
      </div>
      <div v-if="quote?.price_per_million != null || cacheRate != null" class="my-2 flex flex-wrap items-center justify-between gap-2">
        <strong v-if="quote?.price_per_million != null" class="amount">{{ formatPaidPrice(model, Number(quote.price_per_million.toPrecision(6)), 1, 1) }}</strong>
        <div v-if="cacheRate != null" class="flex items-center gap-2 text-xs">
          <svg class="cache-ring" viewBox="0 0 44 44" aria-hidden="true">
            <circle cx="22" cy="22" r="18" stroke="currentColor" opacity=".15" />
            <circle v-if="cacheRate > 0" cx="22" cy="22" r="18" pathLength="100" :stroke-dasharray="(cacheRate * 100) + ' 100'" stroke="currentColor" />
          </svg>
          <span>{{ t('modelPlaza.compare.cache') }}<strong class="block text-base text-ink">{{ formatMonitorPercent(cacheRate) }}</strong></span>
        </div>
      </div>
      <template v-if="quote?.price_per_million != null">
        <div class="flex flex-wrap items-baseline gap-2 text-xs">
          <strong v-if="quote.change_percent != null" class="delta" :class="{ up: quote.change_percent > 0 }">
            {{ quote.change_percent > 0 ? '+' : '' }}{{ Number(quote.change_percent.toFixed(2)) }}%
          </strong>
          <span>{{ t(quote.full_window ? 'modelPlaza.compare.window' : 'modelPlaza.compare.partialWindow') }}</span>
        </div>
      </template>
      <p v-else class="my-5 text-center text-sm">
        {{ t(comparison.estimates === 'loading' ? 'modelPlaza.loading' : comparison.estimates === 'error' ? 'modelPlaza.compare.estimatesFailed' : 'modelPlaza.compare.noEstimate') }}
      </p>
      <PlazaEstimateTrend v-if="quote && (quote.price_per_million != null || quote.hours.some(h => h.price_per_million != null))" :model="model" :hours="quote.hours" :hour="hour" :group-name="group.name" @inspect="$emit('inspect', $event)" />
    </div>
    <dl v-if="priced" class="my-4 grid gap-2.5 text-sm text-ink-soft">
      <div>
        <dt>{{ t('modelPlaza.table.rate') }}</dt>
        <dd>{{ rate }}×<span v-if="token" class="text-xs font-normal text-ink-soft"> · {{ t('modelPlaza.tokenUnit') }}</span></dd>
      </div>
      <div v-for="(row, i) of rows" :key="i">
        <dt>{{ row.label }}</dt><dd>{{ paid(row.value) }}<span v-if="!token"> {{ t(unit.unit) }}</span></dd>
      </div>
    </dl>
    <div class="mt-auto pt-2">
      <RouterLink
        v-if="available && comparison.monitor === 'ready'"
        :to="{ path: '/monitor', query: { range: '24h', platform: model.platform, model: model.name, group: String(group.id), group_by: 'platform_group_model' } }"
        class="flex flex-wrap items-center gap-2 border-t border-rule py-3 text-xs text-ink-soft hover:text-signal"
      >
        <span>{{ t('channelMonitorV2.detail.range.24h') }}<template v-if="partial && status !== 'partial'"> · {{ t('channelMonitorV2.partialCoverage') }}</template>
          <time v-if="comparison.coverage?.data_through" :datetime="comparison.coverage.data_through" class="block">{{ t('channelMonitorV2.updatedTo', { time: formatTime(comparison.coverage.data_through) }) }}</time>
          <span class="mt-0.5 block">{{ t('channelMonitorV2.metrics.successRate') }} · {{ t('channelMonitorV2.metrics.ttftP50') }}</span>
        </span>
        <strong class="ml-auto text-sm text-ink">{{ metrics ? formatMonitorPercent(metrics.success_rate) + ' · ' + formatMonitorMs(metrics.ttft.p50_ms) : '—' }}</strong>
        <Icon name="arrowRight" size="sm" />
      </RouterLink>
      <RouterLink v-if="action" :to="action.to" class="action" :aria-label="t(action.label) + ' · ' + group.name">
        {{ t(action.label) }}<Icon name="arrowRight" size="sm" />
      </RouterLink>
      <p v-else-if="auth.isAuthenticated && comparison.access === 'loading'" class="text-center text-sm text-ink-soft">{{ t('modelPlaza.loading') }}</p>
      <p v-else-if="!available && comparison.access === 'ready' && priced" class="text-center text-sm text-ink-soft">{{ t('modelPlaza.compare.unavailable') }}</p>
    </div>
  </article>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { ModelPlazaGroup, PlazaComparison } from '@/api/modelPlaza'
import type { GroupPlatform } from '@/types'
import { useAuthStore } from '@/stores/auth'
import { FeatureFlags, isFeatureFlagEnabled } from '@/utils/featureFlags'
import { formatMonitorMs, formatMonitorPercent } from '@/features/channel-monitor-v2/monitorFormat'
import Icon from '@/components/icons/Icon.vue'
import PlatformIcon from '@/components/common/PlatformIcon.vue'
import PlazaEstimateTrend from './PlazaEstimateTrend.vue'
import { formatPaidPrice, hasOpenAIWriteTiers, independentRate, mediaRates, PER_MILLION, requestIntervals, requestUnit, tierLabel, tokenIntervals } from './pricing'

const props = defineProps<{ group: ModelPlazaGroup; comparison: PlazaComparison; hour: string | null }>()
defineEmits<{ inspect: [hour: string | null] }>()
const { t } = useI18n()
const auth = useAuthStore()
const model = computed(() => props.group.models[0])
const token = computed(() => model.value.pricing?.billing_mode === 'token')
const tiers = computed(() => token.value ? tokenIntervals(model.value) : requestIntervals(model.value))
const prices = computed(() => tiers.value[0] ?? model.value.pricing)
const priced = computed(() => token.value ? prices.value?.input_price != null && prices.value.output_price != null : prices.value?.per_request_price != null)
const rate = computed(() => independentRate(model.value, mediaRates(props.group)) ?? props.group.user_rate_multiplier ?? props.group.rate_multiplier)
const unit = computed(() => requestUnit(model.value))
const paid = (value: number | null | undefined) => formatPaidPrice(model.value, value, rate.value, token.value ? PER_MILLION : 1)
const rows = computed(() => {
  const p = prices.value
  if (!p) return []
  if (!token.value) return tiers.value.map(iv => ({ label: tierLabel(iv), value: iv.per_request_price }))
  return [
    { label: t('modelPlaza.table.input'), value: p.input_price },
    { label: t('modelPlaza.table.output'), value: p.output_price },
    { label: t('modelPlaza.cached'), value: p.cache_read_price },
    { label: t(hasOpenAIWriteTiers(model.value, p) ? 'modelPlaza.cacheWrite30m' : 'modelPlaza.cacheWrite'), value: p.cache_write_price },
    { label: t('modelPlaza.cacheWriteHour'), value: p.cache_write_1h_price },
    { label: t('availableChannels.pricing.cacheWrite12hPrice'), value: p.cache_write_12h_price }
  ].filter(row => row.value != null)
})
const available = computed(() => auth.isAuthenticated && props.comparison.access === 'ready' && props.comparison.available.has(props.group.id))
const row = computed(() => available.value && props.comparison.monitor === 'ready' ? props.comparison.metrics.get(props.group.id) : undefined)
const metrics = computed(() => row.value?.metrics.has_samples ? row.value.metrics : undefined)
const partial = computed(() => props.comparison.coverage?.coverage_complete === false)
const formatTime = (timestamp: string) => new Date(timestamp).toLocaleString(undefined, { month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit' })
const status = computed(() => {
  if (!available.value || props.comparison.monitor !== 'ready') return null
  if (!metrics.value) return 'unknown'
  const overall = row.value?.health.overall
  return partial.value && overall === 'healthy' ? 'partial' : overall
})
const cacheRate = computed(() => metrics.value?.cache_rate_available ? metrics.value.cache_rate : null)
const quote = computed(() => available.value && props.comparison.estimates === 'ready' ? props.comparison.quotes.get(props.group.id) : undefined)
const action = computed(() => {
  if (!auth.isAuthenticated) return { to: { path: '/login', query: { redirect: '/model-plaza' } }, label: 'modelPlaza.nav.login' }
  if (!priced.value || props.comparison.access !== 'ready') return null
  const group = String(props.group.id)
  if (available.value) return { to: { path: '/keys', query: { create: '1', group } }, label: 'keys.createKey' }
  if (props.group.subscription_type === 'subscription' && isFeatureFlagEnabled(FeatureFlags.payment) && isFeatureFlagEnabled(FeatureFlags.subscription)) {
    return { to: { path: '/purchase', query: { tab: 'subscription', group } }, label: 'payment.tabSubscribe' }
  }
  return null
})
</script>

<style scoped>
.comparison-card {
  @apply flex min-w-0 flex-col border border-rule bg-surface tabular-nums;
  --accent: #167665;
  border-radius: 20px;
  padding: clamp(12px, 2.4cqw, 22px);
  scroll-snap-align: start;
  container-type: inline-size;
  overflow-wrap: anywhere;
}
:global(.dark .comparison-card) { --accent: #63d8c1; }
.healthy {
  border-color: color-mix(in srgb, var(--accent) 45%, rgb(var(--surface)));
  background: linear-gradient(155deg, color-mix(in srgb, var(--accent) 6%, transparent), rgb(var(--surface)) 65%);
}
.health { @apply ml-auto flex max-w-[50%] shrink-0 items-center gap-1.5 text-xs font-medium text-ink-soft; }
.health::before { content: ''; flex-shrink: 0; width: 7px; height: 7px; background: currentColor; border-radius: 50%; }
.healthy .health { color: var(--accent); }
.warning .health { color: rgb(var(--status-warning)); }
.critical .health { color: rgb(var(--status-danger)); }
.quote { @apply bg-paper-inset text-sm text-ink-soft; border-radius: 15px; padding: clamp(11px, 4cqw, 17px); }
.healthy .quote { background: color-mix(in srgb, var(--accent) 8%, transparent); }
.amount { @apply text-ink; font-size: clamp(22px, 8cqw, 34px); font-weight: 650; letter-spacing: -.025em; line-height: 1.15; }
.healthy .amount, .cache-ring + span strong { color: var(--accent); }
.cache-ring { width: clamp(29px, 10cqw, 40px); transform: rotate(-90deg); fill: none; stroke-width: 4; color: var(--accent); }
.delta { padding: 2px 6px; border-radius: 6px; background: color-mix(in srgb, currentColor 8%, transparent); color: rgb(var(--status-success)); }
.up { color: rgb(var(--status-danger)); }
dl div { @apply flex items-baseline justify-between gap-2; }
dd { @apply text-right font-semibold text-ink; }
.action {
  @apply flex min-h-11 items-center justify-center gap-2 rounded-lg text-sm font-semibold;
  color: var(--accent);
  background: color-mix(in srgb, var(--accent) 8%, transparent);
}
.action:hover { background: color-mix(in srgb, var(--accent) 14%, transparent); }
@container (max-width: 675px) {
  .comparison-card { align-self: start; }
}
</style>
