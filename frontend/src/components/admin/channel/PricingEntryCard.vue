<template>
  <div class="rounded-lg border border-gray-200 bg-gray-50 p-3 dark:border-dark-600 dark:bg-dark-800">
    <!-- Collapsed summary header (clickable) -->
    <div
      class="flex cursor-pointer select-none items-center gap-2"
      @click="collapsed = !collapsed"
    >
      <Icon
        :name="collapsed ? 'chevronRight' : 'chevronDown'"
        size="sm"
        :stroke-width="2"
        class="flex-shrink-0 text-gray-400 transition-transform duration-200"
      />

      <!-- Summary: model tags + billing badge -->
      <div v-if="collapsed" class="flex min-w-0 flex-1 items-center gap-2 overflow-hidden">
        <!-- Compact model tags (show first 3) -->
        <div class="flex min-w-0 flex-1 flex-wrap items-center gap-1">
          <span
            v-for="(m, i) in entry.models.slice(0, 3)"
            :key="i"
            class="inline-flex shrink-0 rounded px-1.5 py-0.5 text-xs"
            :class="getPlatformTagClass(props.platform || '')"
          >
            {{ m }}
          </span>
          <span
            v-if="entry.models.length > 3"
            class="whitespace-nowrap text-xs text-gray-400"
          >
            +{{ entry.models.length - 3 }}
          </span>
          <span
            v-if="entry.models.length === 0"
            class="text-xs italic text-gray-400"
          >
            {{ t('admin.channels.form.noModels') }}
          </span>
        </div>

        <!-- Billing mode badge -->
        <span
          class="flex-shrink-0 rounded-full bg-primary-100 px-2 py-0.5 text-xs font-medium text-primary-700 dark:bg-primary-900/30 dark:text-primary-300"
        >
          {{ billingModeLabel }}
        </span>
      </div>

      <!-- Expanded: show the label "Pricing Entry" or similar -->
      <div v-else class="flex-1 text-xs font-medium text-ink-faint">
        {{ t('admin.channels.form.pricingEntry') }}
      </div>

      <!-- Remove button (always visible, stop propagation) -->
      <button
        type="button"
        @click.stop="emit('remove')"
        class="flex-shrink-0 rounded p-1 text-gray-400 hover:text-danger-500"
      >
        <Icon name="trash" size="sm" />
      </button>
    </div>

    <p v-if="allowNativeCurrency && collapsed" class="mt-1 text-xs text-ink-soft">
      {{ t(auto ? 'admin.channels.form.followDefault' : 'admin.channels.form.manualPrice') }}
      <span v-if="!auto"> · {{ entry.currency || 'USD' }}</span>
    </p>
    <p v-if="preview" class="mt-2 text-xs text-ink-soft" role="status">
      {{ t('admin.channels.form.defaultPreview') }} · {{ sourceLabel }} · {{ preview.currency || 'USD' }} / MTok
      <span v-for="field in previewFields" :key="field.key">
        · {{ t('admin.channels.form.' + field.label) }} {{ preview.currency === 'CNY' ? '¥' : '$' }}{{ perTokenToMTok(field.value) }}
      </span>
      <span v-if="preview.cache_write_as_input">· {{ t('admin.channels.form.cacheWriteAsInput') }}</span>
      <span v-else-if="preview.cache_write_price == null" class="text-amber-700 dark:text-amber-400">
        · {{ t('admin.channels.form.missingCacheWrite') }}
      </span>
    </p>
    <p v-if="lookupError" role="alert" class="mt-2 text-xs text-danger-600">{{ lookupError }}</p>
    <div
      class="collapsible-content"
      :class="{ 'collapsible-content--collapsed': collapsed }"
    >
      <div class="collapsible-inner">
        <!-- Header: Models + Billing Mode -->
        <div class="mt-3 flex items-start gap-2">
          <div class="flex-1">
            <label class="text-xs font-medium text-ink-faint">
              {{ t('admin.channels.form.models') }} <span class="text-danger-500">*</span>
            </label>
            <ModelTagInput
              :models="entry.models"
              :platform="props.platform"
              @update:models="onModelsUpdate($event)"
              :placeholder="t('admin.channels.form.modelsPlaceholder')"
              class="mt-1"
            />
          </div>
          <div class="w-40">
            <label class="text-xs font-medium text-ink-faint">
              {{ t('admin.channels.form.billingMode') }}
            </label>
            <Select
              :modelValue="entry.billing_mode"
              @update:modelValue="emit('update', {
                ...entry,
                billing_mode: $event as BillingMode,
                intervals: [],
                time_pricing: { ...entry.time_pricing, periods: [] },
              })"
              :options="billingModeOptions"
              class="mt-1"
            />
          </div>
        </div>

        <div v-if="allowNativeCurrency" class="mt-3 space-y-1 text-xs">
          <div class="flex flex-wrap items-center gap-2">
            <button type="button" data-mode="auto" :aria-pressed="auto" :disabled="!!blocked || loading || !!candidate"
              class="btn btn-secondary text-xs aria-pressed:bg-primary-100 aria-pressed:text-primary-800 disabled:opacity-60"
              @click="chooseAuto">{{ t('admin.channels.form.followDefault') }}</button>
            <button type="button" data-mode="manual" :aria-pressed="!auto"
              class="btn btn-secondary text-xs aria-pressed:bg-primary-100 aria-pressed:text-primary-800"
              @click="chooseManual">{{ t('admin.channels.form.manualPrice') }}</button>
            <button v-if="auto && !blocked" type="button" class="text-primary-600" :disabled="loading" @click="lookup()">
              {{ t(loading ? 'admin.channels.form.autoPricingLoading' : 'admin.channels.form.refreshDefault') }}
            </button>
            <button v-if="auto && !loading && usablePriceSnapshot(preview) && preview.currency !== 'CNY'"
              type="button" data-copy-rates class="text-primary-600" @click="copyRates">
              {{ t('admin.channels.form.copyDefaultRates') }}
            </button>
          </div>
          <p v-if="blocked" class="text-ink-soft">{{ t('admin.channels.form.' + blocked) }}</p>
          <p v-else-if="loading && !auto" role="status">{{ t('admin.channels.form.autoPricingLoading') }}</p>
          <div v-else-if="candidate" class="rounded border border-amber-400 p-2">
            <p>{{ t('admin.channels.form.clearRatesHint') }}</p>
            <button type="button" data-confirm-auto class="mt-1 font-medium text-danger-600" @click="confirmAuto">
              {{ t('admin.channels.form.confirmFollow') }}
            </button>
            <button type="button" class="ml-3 text-ink-soft" @click="candidate = undefined">{{ t('common.cancel') }}</button>
          </div>
          <p v-else class="text-ink-soft">{{ t(auto ? 'admin.channels.form.followHint' : 'admin.channels.form.overrideHint') }}</p>
          <p v-if="emptyManualDraft(entry, hideTokenIntervals)" class="text-amber-700 dark:text-amber-400">{{ t('admin.channels.form.manualPriceRequired') }}</p>
        </div>
        <label v-if="!auto" class="mt-3 block text-xs text-gray-500">
          {{ t('admin.channels.form.manualCurrency') }}
          <select :value="entry.currency || 'USD'" class="input ml-2 w-24" @change="emit('update', { ...entry, currency: ($event.target as HTMLSelectElement).value as 'USD' | 'CNY' })">
            <option value="USD">USD ($)</option>
            <option v-if="allowNativeCurrency" value="CNY">CNY (¥)</option>
          </select>
        </label>
        <p v-if="entry.currency === 'CNY'" class="mt-1 text-xs text-gray-500">{{ t('admin.settings.pricing.manualCNYHint') }}</p>
        <div v-if="entry.billing_mode === 'token'">
          <!-- Default prices (fallback when no interval matches) -->
          <label v-if="!auto" class="mt-3 block text-xs font-medium text-ink-faint">
            {{ t('admin.channels.form.defaultPrices') }}
            <span class="ml-1 font-normal text-gray-400">{{ entry.currency === 'CNY' ? '¥' : '$' }}/MTok</span>
          </label>
          <div v-if="!auto" class="pricing-default-grid mt-1 grid gap-2">
            <div>
              <label class="text-xs text-gray-400">{{ t('admin.channels.form.inputPrice') }}</label>
              <input :value="entry.input_price" @input="emitField('input_price', ($event.target as HTMLInputElement).value)"
                type="number" step="any" min="0" class="input mt-0.5 text-sm" :placeholder="t('admin.channels.form.pricePlaceholder')" />
            </div>
            <div>
              <label class="text-xs text-gray-400">{{ t('admin.channels.form.outputPrice') }}</label>
              <input :value="entry.output_price" @input="emitField('output_price', ($event.target as HTMLInputElement).value)"
                type="number" step="any" min="0" class="input mt-0.5 text-sm" :placeholder="t('admin.channels.form.pricePlaceholder')" />
            </div>
            <div>
              <label class="text-xs text-gray-400">{{ t(props.platform === 'openai' ? 'admin.channels.form.cacheWrite30mPrice' : 'admin.channels.form.cacheWrite5mPrice') }}</label>
              <input :value="entry.cache_write_price" @input="emitField('cache_write_price', ($event.target as HTMLInputElement).value)"
                type="number" step="any" min="0" class="input mt-0.5 text-sm" :placeholder="t('admin.channels.form.pricePlaceholder')" />
            </div>
            <div v-if="props.platform !== 'openai'">
              <label class="text-xs text-gray-400">{{ t('admin.channels.form.cacheWrite1hPrice') }}</label>
              <input :value="entry.cache_write_1h_price" @input="emitField('cache_write_1h_price', ($event.target as HTMLInputElement).value)"
                type="number" step="any" min="0" class="input mt-0.5 text-sm" :placeholder="t('admin.channels.form.pricePlaceholder')" />
            </div>
            <div v-if="props.platform === 'openai'">
              <label class="text-xs text-gray-400" :title="t('admin.channels.form.cacheWrite12hHint')">{{ t('admin.channels.form.cacheWrite12hPrice') }}</label>
              <input :value="entry.cache_write_12h_price" @input="emitField('cache_write_12h_price', ($event.target as HTMLInputElement).value)"
                type="number" step="any" min="0" class="input mt-0.5 text-sm" :placeholder="t('admin.channels.form.pricePlaceholder')" />
            </div>
            <div>
              <label class="text-xs text-gray-400">{{ t('admin.channels.form.cacheReadPrice') }}</label>
              <input :value="entry.cache_read_price" @input="emitField('cache_read_price', ($event.target as HTMLInputElement).value)"
                type="number" step="any" min="0" class="input mt-0.5 text-sm" :placeholder="t('admin.channels.form.pricePlaceholder')" />
            </div>
            <div>
              <label class="text-xs text-gray-400">{{ t('admin.channels.form.imageInputPrice') }}</label>
              <input :value="entry.image_input_price" @input="emitField('image_input_price', ($event.target as HTMLInputElement).value)"
                type="number" step="any" min="0" class="input mt-0.5 text-sm" :placeholder="t('admin.channels.form.pricePlaceholder')" />
            </div>
            <div>
              <label class="text-xs text-gray-400">{{ t('admin.channels.form.imageTokenPrice') }}</label>
              <input :value="entry.image_output_price" @input="emitField('image_output_price', ($event.target as HTMLInputElement).value)"
                type="number" step="any" min="0" class="input mt-0.5 text-sm" :placeholder="t('admin.channels.form.pricePlaceholder')" />
            </div>
          </div>

          <div v-if="enableTierMultipliers" class="mt-3 grid max-w-3xl grid-cols-1 gap-2 sm:grid-cols-2 lg:grid-cols-3">
            <div>
              <label class="text-xs text-gray-400">{{ t('admin.channels.form.fastMultiplier') }}</label>
              <input :aria-label="t('admin.channels.form.fastMultiplier')" :value="entry.fast_multiplier" @input="emitField('fast_multiplier', ($event.target as HTMLInputElement).value)"
                type="number" step="any" min="0.000001" class="input mt-0.5 text-sm" :placeholder="t('admin.channels.form.multiplierPlaceholder')" />
            </div>
            <div>
              <label class="text-xs text-gray-400">{{ t('admin.channels.form.flexMultiplier') }}</label>
              <input :aria-label="t('admin.channels.form.flexMultiplier')" :value="entry.flex_multiplier" @input="emitField('flex_multiplier', ($event.target as HTMLInputElement).value)"
                type="number" step="any" min="0.000001" class="input mt-0.5 text-sm" :placeholder="t('admin.channels.form.multiplierPlaceholder')" />
            </div>
            <div v-if="props.platform === 'openai'">
              <label class="text-xs text-gray-400">{{ t('admin.channels.form.ultrafastMultiplier') }}</label>
              <input :aria-label="t('admin.channels.form.ultrafastMultiplier')" :value="entry.ultrafast_multiplier" @input="emitField('ultrafast_multiplier', ($event.target as HTMLInputElement).value)"
                type="number" step="any" min="0.000001" class="input mt-0.5 text-sm" :placeholder="t('admin.channels.form.multiplierPlaceholder')" />
            </div>
          </div>

          <!-- Channel token intervals; the group long-context toggle controls whether tiers apply. -->
          <div v-if="!hideTokenIntervals" class="mt-3">
            <div class="flex items-center justify-between">
              <label class="text-xs font-medium text-ink-faint">
                {{ t('admin.channels.form.intervals') }}
                <span class="ml-1 font-normal text-gray-400">(min, max]</span>
              </label>
              <button type="button" @click="addInterval" class="text-xs text-primary-600 hover:text-primary-700">
                + {{ t('admin.channels.form.addInterval') }}
              </button>
            </div>
            <div v-if="entry.intervals && entry.intervals.length > 0" class="mt-2 space-y-2">
              <IntervalRow :currency="entry.currency"
                v-for="(iv, idx) in entry.intervals"
                :key="idx"
                :interval="iv"
                :platform="props.platform"
                :mode="entry.billing_mode"
                :enable-multipliers="enableTierMultipliers"
                @update="updateInterval(idx, $event)"
                @remove="removeInterval(idx)"
              />
            </div>
          </div>

          <TimePricingSection
            v-if="enableTimePricing"
            :model-value="entry.time_pricing"
            @update:model-value="emit('update', { ...entry, time_pricing: $event })"
          />
        </div>

        <!-- Per-request mode -->
        <div v-else-if="entry.billing_mode === 'per_request'">
          <!-- Default per-request price -->
          <label class="mt-3 block text-xs font-medium text-ink-faint">
            {{ t('admin.channels.form.defaultPerRequestPrice') }}
            <span class="ml-1 font-normal text-gray-400">{{ entry.currency === 'CNY' ? '¥' : '$' }}</span>
          </label>
          <div class="mt-1 w-48">
            <input :value="entry.per_request_price" @input="emitField('per_request_price', ($event.target as HTMLInputElement).value)"
              type="number" step="any" min="0" class="input text-sm" :placeholder="t('admin.channels.form.pricePlaceholder')" />
          </div>

          <!-- Tiers -->
          <div class="mt-3 flex items-center justify-between">
            <label class="text-xs font-medium text-ink-faint">
              {{ t('admin.channels.form.requestTiers') }}
            </label>
            <button type="button" @click="addInterval" class="text-xs text-primary-600 hover:text-primary-700">
              + {{ t('admin.channels.form.addTier') }}
            </button>
          </div>
          <div v-if="entry.intervals && entry.intervals.length > 0" class="mt-2 space-y-2">
            <IntervalRow :currency="entry.currency"
              v-for="(iv, idx) in entry.intervals"
              :key="idx"
              :interval="iv"
              :mode="entry.billing_mode"
              @update="updateInterval(idx, $event)"
              @remove="removeInterval(idx)"
            />
          </div>
          <div v-else class="mt-2 rounded border border-dashed border-gray-300 p-3 text-center text-xs text-gray-400 dark:border-dark-500">
            {{ t('admin.channels.form.noTiersYet') }}
          </div>
        </div>

        <!-- Image/video mode -->
        <div v-else-if="entry.billing_mode === 'image' || entry.billing_mode === 'video'">
          <!-- Default image price (per-request, same as per_request mode) -->
          <label class="mt-3 block text-xs font-medium text-ink-faint">
            {{ entry.billing_mode === 'video' ? t('admin.channels.form.defaultVideoPrice') : t('admin.channels.form.defaultImagePrice') }}
            <span class="ml-1 font-normal text-gray-400">{{ entry.currency === 'CNY' ? '¥' : '$' }}</span>
          </label>
          <div class="mt-1 w-48">
            <input :value="entry.per_request_price" @input="emitField('per_request_price', ($event.target as HTMLInputElement).value)"
              type="number" step="any" min="0" class="input text-sm" :placeholder="t('admin.channels.form.pricePlaceholder')" />
          </div>

          <!-- Image tiers -->
          <div class="mt-3 flex items-center justify-between">
            <label class="text-xs font-medium text-ink-faint">
              {{ entry.billing_mode === 'video' ? t('admin.channels.form.videoTiers') : t('admin.channels.form.imageTiers') }}
            </label>
            <button type="button" @click="addMediaTier" class="text-xs text-primary-600 hover:text-primary-700">
              + {{ t('admin.channels.form.addTier') }}
            </button>
          </div>
          <div v-if="entry.intervals && entry.intervals.length > 0" class="mt-2 space-y-2">
            <IntervalRow :currency="entry.currency"
              v-for="(iv, idx) in entry.intervals"
              :key="idx"
              :interval="iv"
              :mode="entry.billing_mode"
              @update="updateInterval(idx, $event)"
              @remove="removeInterval(idx)"
            />
          </div>
        </div>

        <div class="mt-3 border-t border-gray-200 pt-3 dark:border-dark-600" data-testid="reasoning-effort-multipliers">
          <div class="flex items-center justify-between gap-2">
            <label class="text-xs font-medium text-ink-faint">
              {{ t('admin.channels.form.reasoningEffortMultipliers') }}
            </label>
            <button
              v-if="Object.keys(entry.reasoning_effort_multipliers || {}).length"
              type="button"
              class="text-xs text-gray-500 hover:text-danger-500"
              @click="emit('update', { ...entry, reasoning_effort_multipliers: null })"
            >
              {{ t('admin.channels.form.clearReasoningEffortMultipliers') }}
            </button>
          </div>
          <p class="mt-1 text-xs text-gray-400">{{ t('admin.channels.form.reasoningEffortMultipliersHint') }}</p>
          <div class="mt-2 grid grid-cols-2 gap-2 sm:grid-cols-4 lg:grid-cols-7">
            <label v-for="effort in REASONING_EFFORT_LEVELS" :key="effort" class="text-xs text-ink-faint">
              {{ effort }}
              <input
                :value="entry.reasoning_effort_multipliers?.[effort]"
                :aria-label="t('admin.channels.form.reasoningEffortMultiplierLabel', { effort })"
                :aria-invalid="!isValidPositiveMultiplier(entry.reasoning_effort_multipliers?.[effort])"
                :data-reasoning-effort="effort"
                @input="updateReasoningEffortMultiplier(effort, ($event.target as HTMLInputElement).value)"
                type="number"
                step="any"
                min="0"
                class="input mt-0.5 text-sm"
                :placeholder="t('admin.channels.form.reasoningEffortMultiplierDefault')"
              />
            </label>
          </div>
          <p v-if="reasoningEffortMultiplierError" role="alert" class="mt-1 text-xs text-danger-500">
            {{ reasoningEffortMultiplierError }}
          </p>
        </div>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { ref, computed, nextTick, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import Select from '@/components/common/Select.vue'
import Icon from '@/components/icons/Icon.vue'
import IntervalRow from './IntervalRow.vue'
import ModelTagInput from './ModelTagInput.vue'
import TimePricingSection from './TimePricingSection.vue'
import type { PricingFormEntry, IntervalFormEntry } from './types'
import { perTokenToMTok, getPlatformTagClass, isValidPositiveMultiplier, validateReasoningEffortMultipliers } from './types'
import { REASONING_EFFORT_LEVELS, type ReasoningEffortLevel } from '@/constants/channel'
import type { BillingMode, ModelDefaultPricing } from '@/api/admin/channels'
import channelsAPI from '@/api/admin/channels'
import { applyPriceSnapshot, customPricingReason, emptyManualDraft, followDefault, followsDefault, tokenFields, tokenRateFields, usableNativePreview, usablePriceSnapshot } from '@/utils/channelPricingSnapshot'

const { t } = useI18n()

const props = withDefaults(defineProps<{
  entry: PricingFormEntry
  platform?: string
  hideTokenIntervals?: boolean
  enableTimePricing?: boolean
  enableTierMultipliers?: boolean
  allowNativeCurrency?: boolean
}>(), {
  hideTokenIntervals: false,
  enableTimePricing: false,
  enableTierMultipliers: false,
  allowNativeCurrency: true,
})

const emit = defineEmits<{
  update: [entry: PricingFormEntry]
  remove: []
}>()

// Collapse state: entries with existing models default to collapsed
const collapsed = ref(props.entry.models.length > 0)

const billingModeOptions = computed(() => [
  { value: 'token', label: t('admin.channels.billingMode.token') },
  { value: 'per_request', label: t('admin.channels.billingMode.perRequest') },
  { value: 'image', label: t('admin.channels.billingMode.image') },
  { value: 'video', label: t('admin.channels.billingMode.video') }
])

const billingModeLabel = computed(() => {
  const opt = billingModeOptions.value.find(o => o.value === props.entry.billing_mode)
  return opt ? opt.label : props.entry.billing_mode
})

const reasoningEffortMultiplierError = computed(() =>
  validateReasoningEffortMultipliers(props.entry.reasoning_effort_multipliers, t)
)

function updateReasoningEffortMultiplier(effort: ReasoningEffortLevel, value: string) {
  const multipliers = { ...props.entry.reasoning_effort_multipliers }
  if (value === '') delete multipliers[effort]
  else multipliers[effort] = value
  emit('update', {
    ...props.entry,
    reasoning_effort_multipliers: Object.keys(multipliers).length ? multipliers : null,
  })
}

function emitField(field: keyof PricingFormEntry, value: string) {
  const change = { ...props.entry, [field]: value === '' ? null : value }
  if (props.allowNativeCurrency && field.endsWith('_price')) change.pricingMode = 'manual'
  emit('update', change)
}

function addInterval() {
  const intervals = [...(props.entry.intervals || [])]
  intervals.push({
    min_tokens: 0, max_tokens: null, tier_label: '',
    input_price: null, output_price: null, cache_write_price: null,
    cache_write_1h_price: null,
    cache_write_12h_price: null,
    cache_read_price: null, per_request_price: null,
    input_multiplier: null, output_multiplier: null,
    cache_write_multiplier: null, cache_read_multiplier: null,
    sort_order: intervals.length
  })
  emit('update', { ...props.entry, intervals })
}

function addMediaTier() {
  const intervals = [...(props.entry.intervals || [])]
  const labels = props.entry.billing_mode === 'video'
    ? ['480p', '720p', '1080p']
    : ['1K', '2K', '4K', 'HD']
  intervals.push({
    min_tokens: 0, max_tokens: null, tier_label: labels[intervals.length] || '',
    input_price: null, output_price: null, cache_write_price: null,
    cache_write_1h_price: null,
    cache_write_12h_price: null,
    cache_read_price: null, per_request_price: null,
    input_multiplier: null, output_multiplier: null,
    cache_write_multiplier: null, cache_read_multiplier: null,
    sort_order: intervals.length
  })
  emit('update', { ...props.entry, intervals })
}

function updateInterval(idx: number, updated: IntervalFormEntry) {
  const intervals = [...(props.entry.intervals || [])]
  intervals[idx] = updated
  emit('update', { ...props.entry, intervals })
}

function removeInterval(idx: number) {
  const intervals = [...(props.entry.intervals || [])]
  intervals.splice(idx, 1)
  emit('update', { ...props.entry, intervals })
}

const auto = computed(() => props.allowNativeCurrency && followsDefault(props.entry, props.hideTokenIntervals))
const blocked = computed(() => customPricingReason(props.entry, props.hideTokenIntervals) ||
  (props.entry.models.length !== 1 || props.entry.models[0].includes('*') ? 'autoBlockedModels' : null))
const candidate = ref<ModelDefaultPricing>()
const lookupError = ref('')
const preview = computed(() => candidate.value || (auto.value && !lookupError.value ? props.entry.nativePreview : undefined))
const sourceLabel = computed(() => {
  const price = preview.value
  if (price?.native_cny) return price.native_source_kind
    ? t('admin.channels.form.nativeSource.' + price.native_source_kind)
    : t('admin.channels.form.nativePricing')
  const source = price?.pricing_source
  if (source === 'manual' || source === 'catalog' || source === 'fallback') {
    return t('admin.channels.form.priceSource.' + source)
  }
  return source || t('admin.channels.form.defaultSource')
})
const previewFields = computed(() => {
  const price = preview.value
  const shortWriteIs5m = props.platform !== 'openai' || (price?.native_cny && price.cache_write_1h_price != null)
  const fields = [
    ['input_price', 'inputPrice'], ['output_price', 'outputPrice'], ['cache_read_price', 'cacheReadPrice'],
    ['cache_write_price', shortWriteIs5m ? 'cacheWrite5mPrice' : 'cacheWrite30mPrice'],
    ['cache_write_1h_price', 'cacheWrite1hPrice'], ['cache_write_12h_price', 'cacheWrite12hPrice'],
    ['image_input_price', 'imageInputPrice'], ['image_output_price', 'imageTokenPrice']
  ] as const
  return fields.flatMap(([key, label]) => {
    if (key === 'cache_write_price' && price?.cache_write_as_input) return []
    const value = price?.[key]
    if (key.startsWith('image_') && value === 0) return []
    return value == null ? [] : [{ key, label, value }]
  })
})
const loading = ref(false)
let lookupId = 0

function resetLookup() {
  lookupId++
  lookupError.value = ''
  candidate.value = undefined
  loading.value = false
}

// Parent forms replace the entire row on each edit. Multipliers do not change a base quote.
watch([
  () => props.platform, () => props.entry.models.join('\0'), () => props.entry.billing_mode,
  () => props.entry.pricingMode, () => props.entry.currency, blocked,
  ...tokenFields.map(field => () => props.entry[field]),
], resetLookup)
watch(() => props.entry.nativePreview, price => {
  if (price) resetLookup()
})
watch(collapsed, closed => {
  if (!closed && auto.value && !preview.value && !loading.value) void lookup()
})

function chooseManual() {
  resetLookup()
  if (auto.value) emit('update', { ...props.entry, pricingMode: 'manual', nativePreview: undefined })
}

function chooseAuto() {
  if (auto.value || blocked.value) return
  void lookup()
}

function copyRates() {
  const price = preview.value
  if (!auto.value || !usablePriceSnapshot(price) || price.currency === 'CNY') return
  emit('update', {
    ...props.entry, ...tokenRateFields(price), pricingMode: 'manual', nativePreview: undefined, currency: 'USD',
  })
}

function confirmAuto() {
  if (candidate.value && !blocked.value) emit('update', followDefault(props.entry, candidate.value))
}

async function onModelsUpdate(models: string[]) {
  resetLookup()
  emit('update', { ...props.entry, models, nativePreview: undefined })
  await nextTick()
  if (auto.value || !props.allowNativeCurrency) await lookup()
}

function failLookup(message: string) {
  lookupError.value = message
  if (props.entry.nativePreview) emit('update', { ...props.entry, nativePreview: undefined })
}

async function lookup() {
  if (blocked.value || loading.value || (!props.allowNativeCurrency && !followsDefault(props.entry, props.hideTokenIntervals))) return
  const id = ++lookupId
  const model = props.entry.models[0]
  loading.value = true
  lookupError.value = ''
  try {
    const price = await channelsAPI.getModelDefaultPricing(model)
    await nextTick()
    if (id !== lookupId) return
    if (!props.allowNativeCurrency) {
      const updated = applyPriceSnapshot(props.entry, price)
      if (updated && !updated.nativePreview && updated.currency === 'USD') emit('update', updated)
      else failLookup(t('admin.channels.form.autoPricingMissing', { models: model }))
    } else if (usableNativePreview(price) || usablePriceSnapshot(price)) {
      if (auto.value) emit('update', { ...props.entry, nativePreview: price })
      else candidate.value = price
    } else {
      failLookup(t('admin.channels.form.autoPricingMissing', { models: model }))
    }
  } catch {
    await nextTick()
    if (id === lookupId) failLookup(t('admin.channels.form.autoPricingError'))
  } finally {
    if (id === lookupId) loading.value = false
  }
}
</script>

<style scoped>
.pricing-default-grid {
  grid-template-columns: repeat(auto-fit, minmax(8rem, 1fr));
}

.collapsible-content {
  display: grid;
  grid-template-rows: 1fr;
  transition: grid-template-rows 0.25s ease;
}

.collapsible-content--collapsed {
  grid-template-rows: 0fr;
}

.collapsible-inner {
  overflow: hidden;
}
</style>
