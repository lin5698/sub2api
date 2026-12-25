<template>
  <div class="plaza-pricing-table overflow-x-auto" :style="accentStyle">
    <table class="w-full min-w-[900px] table-auto border-collapse text-sm tabular-nums">
      <colgroup>
        <col class="w-[25%]" />
        <col class="w-[11%]" />
        <col class="w-[9%]" />
        <col class="w-[14%]" />
        <col class="w-[11%]" />
        <col class="w-[8%]" />
        <col class="w-[14%]" />
        <col class="w-[8%]" />
      </colgroup>
      <thead>
        <tr class="font-read text-[11px] font-medium text-ink-faint">
          <th
            rowspan="2"
            class="border-r border-gray-100 py-2.5 pl-5 pr-4 text-left align-middle dark:border-dark-700/60"
          >
            {{ t('modelPlaza.table.model') }}
          </th>
          <th colspan="3" class="pz-bg pt-2 text-center">
            <div class="pz-title border-b pb-2 font-semibold">
              {{ t('modelPlaza.table.paidPrice') }}
              <span v-if="hasTokenModels" class="pz-unit ml-1 font-normal">{{ t('modelPlaza.table.unitPerMillion') }}</span>
            </div>
          </th>
          <th
            colspan="3"
            class="border-l border-gray-100 pt-2 text-center dark:border-dark-700/60"
          >
            <div class="border-b border-rule-strong pb-2 text-ink-soft">
              {{ t('modelPlaza.table.officialPrice') }}
              <span class="ml-1 font-normal text-ink-faint">{{ t('modelPlaza.table.unitPerMillion') }}</span>
            </div>
          </th>
          <th
            rowspan="2"
            class="border-l border-gray-100 py-2.5 pl-3 pr-5 text-right align-middle dark:border-dark-700/60"
          >
            {{ t('modelPlaza.table.rate') }}
          </th>
        </tr>
        <tr
          class="border-b border-rule text-left font-read text-[11px] font-medium leading-4 text-ink-faint"
        >
          <th class="pz-bg px-3 py-2 font-medium">{{ t('modelPlaza.table.input') }}</th>
          <th class="pz-bg px-3 py-2 font-medium">{{ t('modelPlaza.table.output') }}</th>
          <th class="pz-bg px-3 py-2 font-medium">{{ t('modelPlaza.table.cache') }}</th>
          <th class="border-l border-gray-100 px-3 py-2 font-medium dark:border-dark-700/60">
            {{ t('modelPlaza.table.input') }}
          </th>
          <th class="px-3 py-2 font-medium">{{ t('modelPlaza.table.output') }}</th>
          <th class="px-3 py-2 font-medium">{{ t('modelPlaza.table.cache') }}</th>
        </tr>
      </thead>
      <tbody>
        <tr
          v-for="{ model: m, period, key, tiers, requestTiers, officialTiers, rate, canvasLink } in rows"
          :key="key"
          class="border-b border-gray-100 transition-colors last:border-b-0 hover:bg-gray-50/70 dark:border-dark-800 dark:hover:bg-dark-800/50"
        >
          <!-- 模型名 + 非 token 计费模式徽章;分时时段行额外标注时段 -->
          <td class="border-r border-gray-100 py-2.5 pl-5 pr-4 align-middle dark:border-dark-700/60">
            <div class="flex flex-wrap items-center gap-1.5">
              <span class="inline-flex min-w-0 items-center gap-1">
                <span class="min-w-0 font-medium text-ink [overflow-wrap:anywhere]">{{ m.name }}</span>
                <GroupPricingStateBadge v-if="m.deepseek_pricing_state" :group="m" />
                <button
                  type="button"
                  class="inline-flex h-6 w-6 shrink-0 items-center justify-center rounded text-ink-faint transition-colors hover:bg-paper-inset hover:text-signal focus-visible:ring-2 focus-visible:ring-signal"
                  :title="t('modelPlaza.table.copyModelId', { model: m.name })"
                  :aria-label="t('modelPlaza.table.copyModelId', { model: m.name })"
                  @click="copyToClipboard(m.name)"
                >
                  <Icon name="copy" size="sm" aria-hidden="true" />
                </button>
              </span>
              <RouterLink v-if="m.media_capabilities && !period" :to="{ path: '/docs', query: { chapter: 'understand', model: m.name } }"
                class="flex flex-wrap gap-1 text-xs font-medium text-signal hover:underline">
                <span v-for="flag in mediaCapabilityKeys.filter(key => m.media_capabilities?.[key])" :key="flag" class="rounded-md bg-signal/10 px-2 py-1">
                  {{ t('admin.accounts.openai.mediaFlags.' + flag) }}
                </span>
                <span class="self-center">→</span>
              </RouterLink>
              <!-- 时段徽章紧跟模型名,其余徽章排在后面,空间不足时先换行的是它们 -->
              <span
                v-if="period"
                class="inline-flex items-center whitespace-nowrap rounded-md bg-gray-100 px-1 py-0.5 font-mono text-[10px] font-medium text-gray-500 dark:bg-dark-700/70 dark:text-dark-300"
                :title="timePricingRowHint(m)"
              >
                <span v-if="m.time_pricing?.weekdays_only" class="mr-1 font-sans">{{
                  t('modelPlaza.table.timePricingWeekdays')
                }}</span>
                {{ formatTimeWindow(period) }}
              </span>
              <span
                v-if="platform && m.platform !== platform"
                :class="[
                  'inline-flex items-center rounded-md px-1.5 py-0.5 text-[10px] font-medium',
                  platformBadgeLightClass(m.platform)
                ]"
              >
                {{ platformLabel(m.platform) }}
              </span>
              <span
                v-if="billingMode(m) !== BILLING_MODE_TOKEN"
                class="rounded-md bg-gray-100 px-1.5 py-0.5 text-[10px] font-medium text-gray-500 dark:bg-dark-700/70 dark:text-dark-300"
              >
                {{ t(requestUnit(m).label) }}
              </span>
              <span v-if="!m.pricing" class="text-xs text-ink-soft">{{ t('modelPlaza.detail.noPricing') }}</span>
              <span
                v-if="m.long_context_basis === 'marginal'"
                class="rounded-md bg-gray-100 px-1.5 py-0.5 text-[10px] font-medium text-gray-500 dark:bg-dark-700/70 dark:text-dark-300"
                :title="t('modelPlaza.table.tierHintMarginal')"
              >
                {{ t('modelPlaza.table.marginalBadge') }}
              </span>
              <span
                v-for="([effort, multiplier]) in reasoningEffortMultipliers(m)"
                :key="effort"
                class="rounded-md bg-warning-50 px-1.5 py-0.5 text-[10px] font-medium text-warning-700 dark:bg-warning-900/20 dark:text-warning-300"
                :title="t('modelPlaza.table.reasoningMultiplierHint', { effort, multiplier })"
                :data-reasoning-effort="effort"
              >
                {{ t('modelPlaza.table.reasoningMultiplierBadge', { effort, multiplier }) }}
              </span>
            </div>
            <div v-if="groupId && !period && m.pricing" class="mt-2 flex flex-wrap gap-3 text-xs font-medium text-signal">
              <button v-if="canCompare" type="button" aria-haspopup="dialog" :aria-label="[t('modelPlaza.compareGroups'), m.name, platformLabel(m.platform)].join(' · ')" @click="$emit('compare', m)">
                {{ t('modelPlaza.compareGroups') }}
              </button>
              <RouterLink v-for="key in ['api','start']" :key="key" :to="{ path: '/docs', query: { chapter: key, model: m.name, protocol: protocolFor(m) } }">
                {{ t(key === 'api' ? 'portal.example' : 'portal.guide') }}
              </RouterLink>
              <RouterLink v-if="canvasLink" :to="canvasLink">{{ t('portal.open') }}</RouterLink>
            </div>
          </td>

          <!-- token 计费:输入 / 输出 / 缓存(写/读),有阶梯时每档一行;档位标签只放输入列,其余列按行对齐 -->
          <template v-if="billingMode(m) === BILLING_MODE_TOKEN">
            <td
              :data-label="t('modelPlaza.table.input')"
              :data-heading="t('modelPlaza.table.paidPrice') + ' · ' + t('modelPlaza.tokenUnit')"
              class="pz-cell px-3 py-2.5 align-middle font-mono font-semibold text-gray-900 dark:text-ink"
            >
              <template v-if="tiers.length">
                <div
                  v-for="(iv, idx) in tiers"
                  :key="idx"
                  class="whitespace-nowrap text-xs leading-5"
                >
                  <span class="mr-1 font-sans font-normal text-ink-faint" :title="tierHint(m)">{{ tierLabel(iv) }}</span>
                  {{ formatPaidPrice(m, iv.input_price, rate, PER_MILLION) }}
                </div>
              </template>
              <template v-else>{{ formatPaidPrice(m, m.pricing?.input_price, rate, PER_MILLION) }}</template>
            </td>
            <td :data-label="t('modelPlaza.table.output')" class="pz-cell px-3 py-2.5 align-middle font-mono font-semibold text-gray-900 dark:text-ink">
              <template v-if="tiers.length">
                <div
                  v-for="(iv, idx) in tiers"
                  :key="idx"
                  class="whitespace-nowrap text-xs leading-5"
                  :title="tierHint(m)"
                  :data-tier="tierLabel(iv)"
                >
                  {{ formatPaidPrice(m, iv.output_price, rate, PER_MILLION) }}
                </div>
              </template>
              <template v-else>{{ formatPaidPrice(m, m.pricing?.output_price, rate, PER_MILLION) }}</template>
            </td>
            <td :data-label="t('modelPlaza.table.cache')" class="pz-cell px-3 py-2.5 align-middle">
              <template v-if="hasTierCachePricing(tiers)">
                <div
                  v-for="(iv, idx) in tiers"
                  :key="idx"
                  class="whitespace-nowrap font-mono text-xs leading-5 text-gray-800 dark:text-ink"
                  :title="tierHint(m)"
                  :data-tier="tierLabel(iv)"
                >
                  <template v-if="hasCachePricing(iv)">
                    <span class="font-sans font-normal text-ink-faint">{{ t('modelPlaza.table.cacheWriteShort') }}</span>
                    {{ cacheWriteQuote(m, iv, rate) }}
                    <span class="ml-1 font-sans font-normal text-ink-faint">{{ t('modelPlaza.table.cacheReadShort') }}</span>
                    {{ formatPaidPrice(m, iv.cache_read_price, rate, PER_MILLION) }}
                  </template>
                  <span v-else class="text-ink-faint">-</span>
                </div>
              </template>
              <div
                v-else-if="m.pricing && hasCachePricing(m.pricing)"
                class="space-y-0.5 font-mono text-xs text-gray-800 dark:text-ink"
              >
                <div>
                  <span class="mr-1 font-sans font-normal text-ink-faint">{{ t('modelPlaza.table.cacheWrite') }}</span>
                  {{ cacheWriteQuote(m, m.pricing, rate) }}
                </div>
                <div>
                  <span class="mr-1 font-sans font-normal text-ink-faint">{{ t('modelPlaza.table.cacheRead') }}</span>
                  {{ formatPaidPrice(m, m.pricing?.cache_read_price, rate, PER_MILLION) }}
                </div>
              </div>
              <span v-else class="text-ink-faint">-</span>
            </td>
          </template>

          <!-- 按次 / 按图片 / 按秒计费：实付区显示各档单价及单位。 -->
          <template v-else>
            <td :data-label="t('modelPlaza.table.paidPrice')" colspan="3" class="pz-cell px-3 py-2.5 align-middle">
              <div
                v-if="requestTiers.length"
                class="flex flex-wrap items-center gap-1.5"
              >
                <span
                  v-for="(iv, idx) in requestTiers"
                  :key="idx"
                  class="inline-flex items-center gap-1 rounded-md bg-gray-100 px-2 py-0.5 font-mono text-xs text-gray-800 dark:bg-dark-700/60 dark:text-ink"
                >
                  <span class="font-sans text-ink-faint">{{ tierLabel(iv) }}</span>
                  {{ formatPaidPrice(m, iv.per_request_price, rate, 1)
                  }}<span class="font-sans text-ink-faint">{{ t(requestUnit(m).unit) }}</span>
                </span>
              </div>
              <template v-else-if="m.pricing?.per_request_price != null">
                <span class="font-mono font-semibold text-gray-900 dark:text-ink">
                  {{ formatPaidPrice(m, m.pricing.per_request_price, rate, 1) }}
                </span>
                <span class="ml-1 text-xs text-ink-faint">{{ t(requestUnit(m).unit) }}</span>
              </template>
              <span v-else class="text-ink-faint">-</span>
            </td>
          </template>

          <!-- 官方价格(参考价,不乘倍率;官方有阶梯时每档一行) -->
          <td
            :data-label="t('modelPlaza.table.input')"
            :data-heading="t('modelPlaza.table.officialPrice') + ' · ' + t('modelPlaza.tokenUnit')"
            class="border-l border-gray-100 px-3 py-2.5 align-middle font-mono text-xs text-gray-500 dark:border-dark-700/60 dark:text-dark-400"
          >
            <template v-if="officialTiers.length">
              <div
                v-for="(iv, idx) in officialTiers"
                :key="idx"
                class="whitespace-nowrap leading-5"
              >
                <span class="mr-1 font-sans text-ink-faint" :title="t('modelPlaza.table.tierHint')">{{ tierLabel(iv) }}</span>
                {{ official(iv.input_price, m.official_pricing?.currency) }}
              </div>
            </template>
            <template v-else>{{ official(m.official_pricing?.input_price, m.official_pricing?.currency) }}</template>
          </td>
          <td :data-label="t('modelPlaza.table.output')" class="px-3 py-2.5 align-middle font-mono text-xs text-gray-500 dark:text-dark-400">
            <template v-if="officialTiers.length">
              <div
                v-for="(iv, idx) in officialTiers"
                :key="idx"
                class="whitespace-nowrap leading-5"
                :title="t('modelPlaza.table.tierHint')"
                :data-tier="tierLabel(iv)"
              >
                {{ official(iv.output_price, m.official_pricing?.currency) }}
              </div>
            </template>
            <template v-else>{{ official(m.official_pricing?.output_price, m.official_pricing?.currency) }}</template>
          </td>
          <td :data-label="t('modelPlaza.table.cache')" class="px-3 py-2.5 align-middle">
            <template v-if="hasTierCachePricing(officialTiers)">
              <div
                v-for="(iv, idx) in officialTiers"
                :key="idx"
                class="whitespace-nowrap font-mono text-xs leading-5 text-gray-500 dark:text-dark-400"
                :title="t('modelPlaza.table.tierHint')"
                :data-tier="tierLabel(iv)"
              >
                <template v-if="hasCachePricing(iv)">
                  <span class="font-sans text-ink-faint">{{ t('modelPlaza.table.cacheWriteShort') }}</span>
                  {{ cacheWriteQuote(m, iv) }}
                  <span class="ml-1 font-sans text-ink-faint">{{ t('modelPlaza.table.cacheReadShort') }}</span>
                  {{ official(iv.cache_read_price, m.official_pricing?.currency) }}
                </template>
                <span v-else class="text-ink-faint">-</span>
              </div>
            </template>
            <div
              v-else-if="m.official_pricing && hasCachePricing(m.official_pricing)"
              class="space-y-0.5 font-mono text-xs text-gray-500 dark:text-dark-400"
            >
              <div>
                <span class="mr-1 font-sans font-normal text-ink-faint">{{ t('modelPlaza.table.cacheWrite') }}</span>
                {{ cacheWriteQuote(m, m.official_pricing) }}
              </div>
              <div>
                <span class="mr-1 font-sans font-normal text-ink-faint">{{ t('modelPlaza.table.cacheRead') }}</span>
                {{ official(m.official_pricing.cache_read_price, m.official_pricing?.currency) }}
              </div>
            </div>
            <span v-else class="text-ink-faint">-</span>
          </td>

          <!-- 折扣倍率(分时时段行展示 生效倍率×时段倍率;生图独立倍率行展示独立倍率;专属倍率划线展示原倍率) -->
          <td
            :data-label="t('modelPlaza.table.rate')"
            class="border-l border-gray-100 py-2.5 pl-3 pr-5 text-right align-middle font-mono text-xs dark:border-dark-700/60"
          >
            <span
              v-if="period"
              class="font-bold text-primary-600 dark:text-primary-400"
              :title="t('modelPlaza.table.timePricingRateHint', { rate: independentRate(m, props) ?? effectiveRate, multiplier: period.multiplier })"
            >{{ Number(rate.toPrecision(10)) }}x</span>
            <span
              v-else-if="independentRate(m, props) != null"
              class="font-bold text-gray-700 dark:text-ink-soft"
            >{{ rate }}x</span>
            <template v-else-if="hasCustomRate">
              <span class="mr-1 text-ink-faint line-through">{{ rateMultiplier }}x</span>
              <span class="font-bold text-primary-600 dark:text-primary-400">{{ effectiveRate }}x</span>
            </template>
            <span v-else class="font-bold text-gray-700 dark:text-ink-soft">{{ effectiveRate }}x</span>
          </td>
        </tr>
      </tbody>
    </table>
  </div>
</template>

<script setup lang="ts">
import { protocolFor } from '@/components/portal/examples'
import { sizes } from '@/components/portal/generate'
import { isMediaModelId } from '@/components/mediaCanvas/models'
import { videoUnitPrice } from '@/components/mediaCanvas/videoPricing'
import { useAuthStore } from '@/stores/auth'
import GroupPricingStateBadge from '@/components/user/GroupPricingStateBadge.vue'
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import Icon from '@/components/icons/Icon.vue'
import { useClipboard } from '@/composables/useClipboard'
import { formatScaled } from '@/utils/pricing'
import {
  type CachePrices, hasOpenAIWriteTiers,
  formatPaidPrice, independentRate, PER_MILLION, requestIntervals, requestUnit, sortByContext, tierLabel, tokenIntervals
} from './pricing'
import { platformAccentColor, platformBadgeLightClass, platformLabel } from '@/utils/platformColors'
import {
  BILLING_MODE_IMAGE,
  BILLING_MODE_TOKEN,
  REASONING_EFFORT_LEVELS,
  type BillingMode
} from '@/constants/channel'
import { mediaCapabilityKeys, type PlazaModel, type PlazaTimePricingPeriod } from '@/api/modelPlaza'
import type { UserPricingInterval } from '@/api/channels'

function reasoningEffortMultipliers(model: PlazaModel): [string, number][] {
  const multipliers = model.pricing?.reasoning_effort_multipliers
  return REASONING_EFFORT_LEVELS.flatMap(effort => {
    const multiplier = multipliers?.[effort]
    return typeof multiplier === 'number' && Number.isFinite(multiplier) && multiplier > 0
      ? [[effort, multiplier] as [string, number]]
      : []
  })
}

defineEmits<{ compare: [model: PlazaModel] }>()
const props = defineProps<{
  canCompare?: boolean
  groupId?: number
  models: PlazaModel[]
  /** 分组平台;实付分区底色随平台着色,未知平台回退品牌青。 */
  platform?: string
  /** 分组默认倍率。 */
  rateMultiplier: number
  /** 用户专属倍率;与默认不同,实付价按此计算并划线展示原倍率。 */
  userRateMultiplier?: number | null
  /** 生图独立倍率:true 时图片计费模型的实付倍率取 imageRateMultiplier,不取分组/专属倍率。 */
  imageRateIndependent?: boolean
  imageRateMultiplier?: number | null
  /** 视频独立倍率开启时，覆盖分组/用户专属倍率，与后端视频计费保持一致。 */
  videoRateIndependent?: boolean
  videoRateMultiplier?: number | null
  /**
   * 高峰窗口描述(含倍率与服务器时区标注),空串/缺省 = 分组未启用高峰。
   * 表格所有价格均为不含高峰因子的口径,该窗口仅用于分时时段行的 tooltip 披露:
   * 与高峰重叠的部分实付还会再乘高峰倍率。
   */
  peakWindow?: string
  peakRateMultiplier?: number | null
}>()

const { t } = useI18n()
const auth = useAuthStore()
const { copyToClipboard } = useClipboard()

/** 实付分区只从平台拿一个主色,浅底/标题/下划线全部由 scoped CSS 用 color-mix 派生。 */
const accentStyle = computed(() => ({ '--plaza-accent': platformAccentColor(props.platform ?? '') }))

const hasTokenModels = computed(() => props.models.some(m => billingMode(m) === BILLING_MODE_TOKEN))

/**
 * 展示顺序:
 * 1. token 计费的排在前,按图/按次计费的沉到末尾——它们的官方 token 价与实付的按张/按次价不同量纲,混排无意义;
 * 2. 组内按官方输出价从高到低,无官方价的排最后;
 * 3. 同价按名称降序(新版本号在前,如 gpt-5.6 先于 gpt-5.5)。
 */
const sortedModels = computed(() => {
  return [...props.models].sort((a, b) => {
    const ta = billingMode(a) === BILLING_MODE_TOKEN
    const tb = billingMode(b) === BILLING_MODE_TOKEN
    if (ta !== tb) return ta ? -1 : 1
    const pa = a.official_pricing?.output_price ?? null
    const pb = b.official_pricing?.output_price ?? null
    if (pa != null && pb != null && pa !== pb) return pb - pa
    if (pa != null && pb == null) return -1
    if (pa == null && pb != null) return 1
    return b.name.localeCompare(a.name)
  })
})

const effectiveRate = computed(() => props.userRateMultiplier ?? props.rateMultiplier)
const hasCustomRate = computed(
  () => props.userRateMultiplier != null && props.userRateMultiplier !== props.rateMultiplier
)

function billingMode(m: PlazaModel): BillingMode {
  return (m.pricing?.billing_mode || BILLING_MODE_TOKEN) as BillingMode
}

const imageSizes = Object.keys(sizes)

function canvasDestination(model: PlazaModel, tiers: UserPricingInterval[]) {
  if (props.groupId == null || !Number.isSafeInteger(props.groupId) || props.groupId < 1) return
  if (!model.pricing || !isMediaModelId(model.name)) return
  if (!['gemini', 'openai', 'grok'].includes(model.platform)) return
  if (props.platform !== 'composite' && props.platform !== model.platform) return
  if (auth.isSimpleMode && (props.platform === 'composite' || model.platform === 'grok')) return
  const query = { model: model.name, group: props.groupId }
  if (model.platform === 'grok' && videoUnitPrice(model) != null) {
    return { path: '/canvas', query: { ...query, mode: 'video' } }
  }
  if (model.pricing.billing_mode !== BILLING_MODE_IMAGE) return
  const allowedSizes = model.platform === 'grok' ? ['1K'] : imageSizes
  const prices = tiers.length
    ? tiers.filter(tier => allowedSizes.includes(tier.tier_label ?? '')).map(tier => tier.per_request_price)
    : [model.pricing.per_request_price]
  if (prices.some(price => price != null && Number.isFinite(price) && price >= 0)) {
    return { path: '/canvas', query }
  }
}

/** 价格统一保底 2 位小数,更长的有效小数原样保留。 */
const MIN_DECIMALS = 2

/** 每个模型仅解析一次档位；展示标准行和分时行时才乘倍率，金额计算前不舍入。 */
const rows = computed(() =>
  sortedModels.value.flatMap(model => {
    const tiers = tokenIntervals(model)
    const requestTiers = requestIntervals(model)
    const canvasLink = canvasDestination(model, requestTiers)
    const officialTiers = sortByContext(model.official_pricing?.intervals ?? [])
    const baseRate = independentRate(model, props) ?? effectiveRate.value
    return [null, ...(model.time_pricing?.periods ?? [])].map((period, index) => ({
      model, period, tiers, requestTiers, officialTiers, canvasLink,
      key: JSON.stringify([model.platform, model.name, index]),
      rate: baseRate * (period?.multiplier ?? 1)
    }))
  })
)

/** 官方参考价不乘倍率。 */
function official(value: number | null | undefined, currency?: string): string {
  if (value == null) return '-'
  return formatScaled(value, PER_MILLION, MIN_DECIMALS, currency)
}

function hasCachePricing(prices: CachePrices): boolean {
  return prices.cache_write_price != null || prices.cache_write_1h_price != null ||
    prices.cache_write_12h_price != null || prices.cache_read_price != null
}

/** 有倍率时为实付价；官方价使用原币种，且不乘分组和时段倍率。 */
function cacheWriteQuote(model: PlazaModel, prices: CachePrices, rate?: number): string {
  const format = (value: number | null) => rate == null
    ? official(value, model.official_pricing?.currency)
    : formatPaidPrice(model, value, rate, PER_MILLION)
  const openAI = hasOpenAIWriteTiers(model, prices)
  const parts: string[] = []
  if (prices.cache_write_price != null || !openAI) {
    const short = format(prices.cache_write_price)
    parts.push(openAI ? `(30m ${short})` : short)
  }
  // 通用区间解析可将写价回填到 1h；OpenAI 的两个写入档并非 5m/1h。
  if (!openAI && prices.cache_write_1h_price != null) {
    parts.push(`(1h ${format(prices.cache_write_1h_price)})`)
  }
  if (prices.cache_write_12h_price != null) {
    parts.push(`(12h ${format(prices.cache_write_12h_price)})`)
  }
  return parts.join(' ')
}

/**
 * 时段行 tooltip:仅工作日生效的配置换用带周末回落说明的文案;
 * 分组启用高峰倍率时追加披露——本行价格不含高峰因子,与高峰窗口重叠的部分实付再乘高峰倍率。
 */
function timePricingRowHint(m: PlazaModel): string {
  const key = m.time_pricing?.weekdays_only
    ? 'modelPlaza.table.timePricingRowHintWeekdays'
    : 'modelPlaza.table.timePricingRowHint'
  let hint = t(key, { timezone: m.time_pricing?.timezone })
  if (props.peakWindow) {
    hint += t('modelPlaza.table.timePricingRowHintPeak', {
      window: props.peakWindow,
      multiplier: props.peakRateMultiplier ?? 1
    })
  }
  return hint
}

/** “00:30–08:30”;整分钟的 HH:mm:ss 省略秒。 */
function formatTimeWindow(p: PlazaTimePricingPeriod): string {
  const clock = (v: string) => v.replace(/^(\d{2}:\d{2}):00$/, '$1')
  return `${clock(p.start_time)}–${clock(p.end_time)}`
}

/** 任一档带缓存价才按档渲染缓存列;否则沿用平价的写入/读取两行。 */
function hasTierCachePricing(intervals: UserPricingInterval[]): boolean {
  return intervals.some((iv) =>
    hasCachePricing(iv) || iv.cache_write_multiplier != null || iv.cache_read_multiplier != null
  )
}

/** 档位说明:整单按档计价,或(平台旧规则)仅超出部分按档计价。 */
function tierHint(m: PlazaModel): string {
  return m.long_context_basis === 'marginal'
    ? t('modelPlaza.table.tierHintMarginal')
    : t('modelPlaza.table.tierHint')
}
</script>

<style scoped>
/* 实付分区配色统一从 --plaza-accent(平台主色)派生,新增平台无需扩展样式 */
.plaza-pricing-table {
  container-type: inline-size;
  --pz-title: color-mix(in srgb, var(--plaza-accent) 72%, black);
  --pz-bg: color-mix(in srgb, var(--plaza-accent) 7%, transparent);
  --pz-bg-hover: color-mix(in srgb, var(--plaza-accent) 13%, transparent);
}

.dark .plaza-pricing-table {
  --pz-title: color-mix(in srgb, var(--plaza-accent) 70%, white);
  --pz-bg: color-mix(in srgb, var(--plaza-accent) 6%, transparent);
  --pz-bg-hover: color-mix(in srgb, var(--plaza-accent) 10%, transparent);
}

.pz-bg,
.pz-cell {
  background-color: var(--pz-bg);
}

.pz-cell {
  transition: background-color 150ms cubic-bezier(0.4, 0, 0.2, 1);
}

tbody tr:hover .pz-cell {
  background-color: var(--pz-bg-hover);
}

.pz-title {
  /* color-mix 不可用的老浏览器回退为平台原色 */
  color: var(--plaza-accent);
  color: var(--pz-title);
  border-color: color-mix(in srgb, var(--pz-title) 30%, transparent);
}

.pz-unit {
  color: var(--pz-title);
}

/* 详情弹窗和内嵌列表按容器而非浏览器宽度切换，窄屏每个分区独立标注档位。 */
@container (max-width: 899px) {
  table, tbody { display: block; min-width: 0; }
  colgroup, thead { @apply sr-only; }
  tbody tr { display: grid; grid-template-columns: minmax(0, 1fr); }
  tbody td { @apply border-x-0 px-4 py-2 text-left text-xs; overflow-wrap: anywhere; }
  tbody td[data-label] { @apply text-right; }
  tbody td[data-label]::before {
    content: attr(data-label);
    @apply float-left mr-3 font-sans text-xs font-normal text-ink-soft;
  }
  tbody td[data-heading]::before {
    content: attr(data-heading) ' · ' attr(data-label);
    @apply mb-1 block float-none text-left font-semibold;
  }
  tbody td .whitespace-nowrap { white-space: normal; }
  [data-tier]::before { content: attr(data-tier); @apply mr-1 font-sans font-normal text-ink-soft; }
}
</style>
