<template>
  <!-- Core Stats -->
  <p v-if="!platformsOnly && stats?.usage_basis === 'local'" class="text-sm text-ink-soft">{{ t('usageCoverage.localCards') }}</p>
  <p v-else-if="!platformsOnly && stats?.safe_since" data-testid="user-safe-since" class="text-sm text-ink-soft">
    {{ t('usageCoverage.totalsSince', { date: formatDateTime(stats.safe_since) }) }}
  </p>
  <div v-if="!platformsOnly && (stats || (!isSimple && balance != null))" class="usage-cards portal-metrics grid grid-cols-2 gap-px overflow-hidden rounded-md border border-rule bg-rule tabular-nums xl:grid-cols-4">
    <!-- Balance -->
    <div v-if="!isSimple && balance != null" class="wallet">
      <p class="text-xs font-medium text-ink-soft">{{ t('dashboard.balance') }}</p>
      <p class="text-xl font-bold text-success-700 dark:text-success-400">{{ formatCustomerCredit(balance) }}</p>
      <p class="text-xs text-ink-soft">{{ t('common.available') }}</p>
      <p v-if="frozenBalance" class="text-xs text-ink-soft">{{ t('common.frozenBalance') }} · {{ formatCost(frozenBalance) }}</p>
    </div>

    <!-- API Keys -->
    <div v-if="stats" :class="{ 'col-span-2': isSimple }">
      <p class="text-xs font-medium text-ink-soft">{{ t('dashboard.apiKeys') }}</p>
      <p class="text-xl font-bold text-ink">{{ stats.total_api_keys }}</p>
      <p class="text-xs text-success-700 dark:text-success-400">{{ stats.active_api_keys }} {{ t('common.active') }}</p>
    </div>

    <!-- Today Requests -->
    <div v-if="stats">
      <p class="text-xs font-medium text-ink-soft">{{ t('dashboard.todayRequests') }}</p>
      <p class="text-xl font-bold text-ink">{{ stats.today_requests ?? unavailable }}</p>
      <p class="text-xs text-ink-soft">{{ t('common.total') }}: {{ stats.total_requests?.toLocaleString() ?? unavailable }}</p>
    </div>

    <!-- Today Cost -->
    <div v-if="stats">
      <p class="text-xs font-medium text-ink-soft">{{ t('dashboard.todayCost') }}</p>
      <p class="text-xl font-bold text-ink">
        <span class="text-primary-600 dark:text-primary-400" :title="t('dashboard.actual')">{{ formatCost(stats.today_actual_cost) }}</span>
        <span class="text-sm font-normal text-ink-faint" :title="t('dashboard.standard')"> / {{ formatCost(stats.today_cost) }}</span>
      </p>
      <p class="text-xs">
        <span class="text-ink-soft">{{ t('common.total') }}: </span>
        <span class="text-primary-600 dark:text-primary-400" :title="t('dashboard.actual')">{{ formatCost(stats.total_actual_cost) }}</span>
        <span class="text-ink-faint" :title="t('dashboard.standard')"> / {{ formatCost(stats.total_cost) }}</span>
      </p>
    </div>

    <!-- Token Stats -->
    <!-- Today Tokens -->
    <div v-if="stats">
      <p class="text-xs font-medium text-ink-soft">{{ t('dashboard.todayTokens') }}</p>
      <p class="text-xl font-bold text-ink">{{ formatTokens(stats.today_tokens) }}</p>
      <p v-if="stats.today_tokens != null" class="text-xs text-ink-soft">{{ t('dashboard.input') }}: {{ formatTokens(stats.today_input_tokens) }} / {{ t('dashboard.output') }}: {{ formatTokens(stats.today_output_tokens) }} / {{ t('dashboard.cache') }}: {{ formatCache(stats.today_cache_creation_tokens, stats.today_cache_read_tokens) }}</p>
    </div>

    <!-- Total Tokens -->
    <div v-if="stats">
      <p class="text-xs font-medium text-ink-soft">{{ t('dashboard.totalTokens') }}</p>
      <p class="text-xl font-bold text-ink">{{ formatTokens(stats.total_tokens) }}</p>
      <p v-if="stats.total_tokens != null" class="text-xs text-ink-soft">{{ t('dashboard.input') }}: {{ formatTokens(stats.total_input_tokens) }} / {{ t('dashboard.output') }}: {{ formatTokens(stats.total_output_tokens) }} / {{ t('dashboard.cache') }}: {{ formatCache(stats.total_cache_creation_tokens, stats.total_cache_read_tokens) }}</p>
    </div>

    <!-- Performance (RPM/TPM) -->
    <div v-if="stats">
      <p class="text-xs font-medium text-ink-soft">{{ t('dashboard.performance') }}</p>
      <div class="flex flex-wrap items-baseline gap-2">
        <p class="text-xl font-bold text-ink">{{ formatTokens(stats.rpm) }}</p>
        <span class="text-xs text-ink-soft">RPM</span>
      </div>
      <div class="flex flex-wrap items-baseline gap-2">
        <p class="text-sm font-semibold text-primary-600 dark:text-primary-400">{{ formatTokens(stats.tpm) }}</p>
        <span class="text-xs text-ink-soft">TPM</span>
      </div>
      <p class="text-xs text-ink-soft">{{ t('usageCoverage.lastFiveMinutes') }}</p>
    </div>

    <!-- Avg Response Time -->
    <div v-if="stats">
      <p class="text-xs font-medium text-ink-soft">{{ t('dashboard.avgResponse') }}</p>
      <p class="text-xl font-bold text-ink">{{ stats.average_duration_ms == null ? unavailable : formatDuration(stats.average_duration_ms) }}</p>
      <p class="text-xs text-ink-soft">{{ stats.safe_since ? t('usageCoverage.since', { date: formatDateTime(stats.safe_since) }) : t('usageCoverage.allTime') }}</p>
    </div>
  </div>

  <!-- Per-platform usage and quotas -->
  <div v-if="!isSimple && platformCards.length > 0" class="card p-4">
   <div class="mb-3 flex flex-wrap items-center justify-between gap-2">
   <h2 class="text-sm font-semibold text-ink">{{ t('dashboard.platformBreakdown') }}</h2>
   <span class="text-xs text-ink-soft">
   {{ t('dashboard.platformCount', { count: platformCount }) }}
   </span>
   </div>
   <div class="grid grid-cols-[repeat(auto-fit,minmax(min(100%,15rem),1fr))] gap-3">
   <div
   v-for="item in platformCards"
   :key="item.platform"
   data-testid="platform-card"
   :data-platform="item.platform"
   :class="[ 'min-w-0 rounded-md border p-3 [overflow-wrap:anywhere]', item.isOther ? 'border-dashed border-rule-strong bg-paper-inset dark:border-dark-500 ' : 'border-rule dark:border-dark-600' ]"
   >
   <div class="flex flex-wrap items-center justify-between gap-1">
   <span class="text-sm font-semibold text-ink">
   {{ item.isOther ? t('dashboard.platformOther') : platformLabel(item.platform) }}
   </span>
   <span v-if="stats" class="font-mono text-sm text-primary-600 dark:text-primary-400" :title="t('dashboard.actual')">
   {{ formatCost(item.total_actual_cost) }}
   </span>
   </div>
   <div v-if="stats" class="mt-2 space-y-1 text-xs">
   <div class="flex items-center justify-between">
   <span class="text-ink-soft">{{ t('dashboard.todayCost') }}</span>
   <span class="font-mono text-ink">{{ formatCost(item.today_actual_cost) }}</span>
   </div>
   <div class="flex items-center justify-between">
   <span class="text-ink-soft">{{ t('dashboard.requests') }}</span>
   <span class="font-mono text-ink">
   {{ item.isOther ? '-' : item.total_requests?.toLocaleString() ?? unavailable }}
   </span>
   </div>
   <div class="flex items-center justify-between">
   <span class="text-ink-soft">{{ t('dashboard.tokens') }}</span>
   <span class="font-mono text-ink">
   {{ item.isOther ? '-' : formatTokens(item.total_tokens) }}
   </span>
   </div>
   </div>

   <!-- Quota 区：仅当 quota 配置存在、非 __other__ 且至少有一个窗口配了 limit 时显示 -->
   <div v-if="hasAnyLimit(item.quota) && !item.isOther" class="mt-3 space-y-1.5 border-t border-rule pt-2">
   <p class="text-[10px] text-ink-faint">
   {{ t('dashboard.platformQuota.title') }}
   </p>
   <template v-for="w in (['daily', 'weekly', 'monthly'] as const)" :key="w">
   <div v-if="quotaVal(item.quota, `${w}_limit_usd`) != null" class="space-y-0.5">
   <!-- limit=0：完全禁用 -->
   <template v-if="(quotaVal(item.quota, `${w}_limit_usd`) as number) === 0">
   <div class="flex items-center justify-between text-xs">
   <span class="text-ink-soft">{{ t(`dashboard.platformQuota.${w}`) }}</span>
   <span class="font-mono text-danger-500">{{ t('dashboard.platformQuota.disabled') }}</span>
   </div>
   <div class="h-1.5 w-full overflow-hidden rounded-full bg-rule">
   <div class="h-full w-full rounded-full bg-danger-500" />
   </div>
</template>
   <!-- limit>0：正常用量进度条 -->
   <template v-else>
   <div class="flex items-center justify-between text-xs">
   <span class="text-ink-soft">{{ t(`dashboard.platformQuota.${w}`) }}</span>
   <span class="font-mono text-ink">
   {{ formatCustomerCredit(quotaVal(item.quota, `${w}_usage_usd`) as number) }} / {{ formatCustomerCredit(quotaVal(item.quota, `${w}_limit_usd`) as number) }}
   </span>
   </div>
   <div class="h-1.5 w-full overflow-hidden rounded-full bg-rule">
   <div
   class="h-full rounded-full transition-all"
   :class="quotaBarClass(calcPercent((quotaVal(item.quota, `${w}_usage_usd`) as number) ?? 0, quotaVal(item.quota, `${w}_limit_usd`) as number))"
   :style="{ width: calcPercent((quotaVal(item.quota, `${w}_usage_usd`) as number) ?? 0, quotaVal(item.quota, `${w}_limit_usd`) as number) + '%' }"
   />
   </div>
   <p class="text-xs text-ink-soft">
   {{ t('dashboard.quotaLeft') }} · {{ formatCustomerCredit(Math.max(0, (quotaVal(item.quota, `${w}_limit_usd`) as number) - ((quotaVal(item.quota, `${w}_usage_usd`) as number) ?? 0))) }}
   </p>
   <p v-if="quotaVal(item.quota, `${w}_window_resets_at`)" class="text-[10px] text-ink-faint">
   {{ t('dashboard.platformQuota.resetsAt', { time: formatResetTime(quotaVal(item.quota, `${w}_window_resets_at`) as string) }) }}
   </p>
   </template>
   </div>
   </template>
   </div>
   </div>
   </div>
  </div>
  <section v-if="!platformsOnly && !isSimple && wallet" class="wallet-history card space-y-3 p-4 tabular-nums" aria-labelledby="wallet-history-title">
    <div class="flex flex-wrap items-baseline gap-x-3 gap-y-1">
      <h2 id="wallet-history-title" class="font-semibold">{{ t('dashboard.walletHistory') }}</h2>
      <p class="text-xs text-ink-soft">{{ t('dashboard.walletBasis') }}</p>
    </div>
    <div class="grid gap-3 xl:grid-cols-4">
      <div class="grid gap-2 sm:grid-cols-3 xl:col-span-3" role="group" aria-labelledby="wallet-history-title">
        <button v-for="(period, index) in wallet.periods" :key="period.days" type="button"
          class="flex min-w-0 items-center justify-between gap-1 rounded-xl border p-3 text-left hover:bg-paper-inset sm:flex-col sm:items-start"
          :class="index === selectedPeriod ? 'border-signal bg-paper-inset text-signal' : 'border-rule'"
          :aria-pressed="index === selectedPeriod" @click="selectedPeriod = index">
          <span class="shrink-0 text-xs">{{ period.label }}</span>
          <strong class="min-w-0 [overflow-wrap:anywhere]">{{ period.cost == null ? unavailable : formatCustomerCredit(period.cost) }}</strong>
        </button>
      </div>
      <div class="flex min-w-0 flex-col justify-center gap-1 text-xs text-ink-soft xl:pl-2" aria-live="polite">
        <span>{{ t('dashboard.walletRemaining') }}</span>
        <strong class="text-lg text-ink">{{ wallet.timeRemaining }}</strong>
        <span v-if="wallet.dailySpend != null">{{ t('dashboard.walletDaily', { period: wallet.selected.label, cost: formatCustomerCredit(wallet.dailySpend) }) }}</span>
      </div>
    </div>
  </section>
</template>

<script setup lang="ts">
import { formatCustomerCredit, formatUsageCredit } from '@/utils/billingCredits'
import { formatDateTime } from '@/utils/format'
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import type { PlatformDashboardStats, UserDashboardStats as UserStatsType } from '@/api/usage'
import type { PlatformQuotaItem } from '@/types'

interface FusedPlatformCard {
  platform: string
  total_actual_cost: number | null
  today_actual_cost: number | null
  total_requests: number | null
  total_tokens: number | null
  isOther?: boolean
  quota?: PlatformQuotaItem
}

const props = defineProps<{
  stats: UserStatsType | null
  frozenBalance?: number
  balance?: number
  isSimple: boolean
  platformsOnly?: boolean
  platformQuotas?: PlatformQuotaItem[] | null
}>()
const { t } = useI18n()
const unavailable = computed(() => t('usageStatsIncomplete.short'))
const selectedPeriod = ref(1)
const wallet = computed(() => {
  const { stats, balance } = props
  if (!stats || balance == null) return null
  const periods = [
    { label: t('dashboard.wallet24h'), days: 1, cost: stats.wallet_cost_24h },
    { label: t('dashboard.wallet7d'), days: 7, cost: stats.wallet_cost_7d },
    { label: t('dashboard.wallet30d'), days: 30, cost: stats.wallet_cost_30d },
  ]
  const selected = periods[selectedPeriod.value]
  if (selected.cost == null) return { periods, selected, dailySpend: null, timeRemaining: unavailable.value }
  const dailySpend = selected.cost / selected.days
  const days = balance / dailySpend
  const timeRemaining = balance <= 0 ? t('dashboard.walletEmpty')
    : dailySpend <= 0 ? t('dashboard.walletNoSpend')
    : days >= 1 ? t('dashboard.walletDays', { count: Math.round(days * 10) / 10 })
    : days * 24 < 1 ? t('dashboard.walletUnderHour')
    : t('dashboard.walletHours', { count: Math.round(days * 24 * 10) / 10 })
  return { periods, selected, dailySpend, timeRemaining }
})

const PLATFORM_LABELS: Record<string, string> = {
  anthropic: 'Claude',
  openai: 'OpenAI',
  gemini: 'Gemini',
  antigravity: 'Antigravity',
  grok: 'Grok',
  kimi: 'Kimi',
  zhipu: 'Zhipu GLM',
  deepseek: 'DeepSeek',
  minimax: 'MiniMax',
  typesafe: 'TypeSafe / Jev',
}

const platformLabel = (p: string) => PLATFORM_LABELS[p] ?? p

// 处理"各平台之和 < 总值"的差值：后端按平台聚合时过滤了无法归属平台的行
// （group 与 account 都缺 platform）。这里把差值作为"其他"卡片显式展示，
// 避免总值与平台拆分加总对不上。
const OTHER_THRESHOLD = 0.0001
const platformCards = computed<FusedPlatformCard[]>(() => {
  // 建立 by_platform Map
  const byPlat = new Map<string, PlatformDashboardStats>()
  for (const item of props.stats?.by_platform ?? []) byPlat.set(item.platform, item)

  // 建立 quota Map。三档全空的记录不产生卡片，挂到卡片上也不渲染配额区。
  const byQuota = new Map<string, PlatformQuotaItem>()
  for (const q of props.platformQuotas ?? []) byQuota.set(q.platform, q)

  // 卡片集合 = 有用量的平台 ∪ 至少配置了一档限额的平台。
  // 三档全空的限额记录等价于不限额，不单独产生卡片。
  // 后端 by_platform / quota 接口均不会返回 platform='__other__'，
  // 无需显式排除；__other__ 由下方差值补差逻辑单独追加。
  const platforms = new Set<string>(byPlat.keys())
  for (const [platform, q] of byQuota) {
   if (hasAnyLimit(q)) platforms.add(platform)
  }

  const PLATFORM_ORDER = ['anthropic', 'openai', 'gemini', 'antigravity', 'grok', 'typesafe']
  const cards: FusedPlatformCard[] = []

  for (const p of platforms) {
   const stat = byPlat.get(p)
   cards.push({
   platform: p,
   total_actual_cost: props.stats?.total_actual_cost == null ? null : (stat ? stat.total_actual_cost : 0),
   today_actual_cost: props.stats?.today_actual_cost == null ? null : (stat ? stat.today_actual_cost : 0),
   total_requests: props.stats?.total_requests == null ? null : (stat ? stat.total_requests : 0),
   total_tokens: props.stats?.total_tokens == null ? null : (stat ? stat.total_tokens : 0),
   quota: byQuota.get(p),
   })
  }

  // 排序：按 PLATFORM_ORDER，未知平台按名称排序
  cards.sort((a, b) => {
   const ai = PLATFORM_ORDER.indexOf(a.platform)
   const bi = PLATFORM_ORDER.indexOf(b.platform)
   if (ai === -1 && bi === -1) return a.platform.localeCompare(b.platform)
   if (ai === -1) return 1
   if (bi === -1) return -1
   return ai - bi
  })

  // __other__ 补差逻辑：只对 by_platform 有 usage 数据的总和计算
  const total = props.stats?.total_actual_cost
  const today = props.stats?.today_actual_cost
  const diffTotal = total == null ? null : Math.max(0, total - cards.reduce((sum, card) => sum + (card.total_actual_cost ?? 0), 0))
  const diffToday = today == null ? null : Math.max(0, today - cards.reduce((sum, card) => sum + (card.today_actual_cost ?? 0), 0))

  if ((diffTotal ?? 0) > OTHER_THRESHOLD || (diffToday ?? 0) > OTHER_THRESHOLD) {
   cards.push({
   platform: '__other__',
   total_actual_cost: diffTotal,
   today_actual_cost: diffToday,
   total_requests: 0,
   total_tokens: 0,
   isOther: true,
   })
  }

  return cards
})

// 标题右侧的平台计数 = 实际渲染的平台卡片数，不含"其他"差额卡。
const platformCount = computed(() => platformCards.value.filter((c) => !c.isOther).length)

// Quota helpers

type QuotaWindow = 'daily' | 'weekly' | 'monthly'
type QuotaField = `${QuotaWindow}_limit_usd` | `${QuotaWindow}_usage_usd` | `${QuotaWindow}_window_resets_at`

function quotaVal(q: PlatformQuotaItem | undefined, key: QuotaField): PlatformQuotaItem[QuotaField] {
  return q?.[key]
}

function hasAnyLimit(q: PlatformQuotaItem | undefined): boolean {
  if (!q) return false
  return q.daily_limit_usd != null || q.weekly_limit_usd != null || q.monthly_limit_usd != null
}

function calcPercent(usage: number, limit: number): number {
  if (!limit || limit <= 0) return 0
  return Math.min(100, Math.max(0, Math.round((usage / limit) * 100)))
}

function quotaBarClass(p: number): string {
  if (p >= 95) return 'bg-danger-500'
  if (p >= 75) return 'bg-warning-500'
  return 'bg-success-500'
}

function formatResetTime(iso: string | null | undefined): string {
  if (!iso) return ''
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return iso
  return d.toLocaleString(undefined, {
   month: 'numeric',
   day: 'numeric',
   hour: '2-digit',
   minute: '2-digit',
   hour12: false,
  })
}

const formatCost = (cost: number | null) => cost == null ? unavailable.value : formatUsageCredit(cost)
const formatCache = (creation: number | null, read: number | null) =>
  creation == null || read == null ? unavailable.value : formatTokens(creation + read)
const formatTokens = (t: number | null) => {
  if (t == null) return unavailable.value
  if (t >= 1_000_000) return `${(t / 1_000_000).toFixed(1)}M`
  if (t >= 1000) return `${(t / 1000).toFixed(1)}K`
  return t.toString()
}
const formatDuration = (ms: number) => ms >= 1000 ? `${(ms / 1000).toFixed(2)}s` : `${ms.toFixed(0)}ms`
</script>

<style scoped>
.portal-metrics > div {
  @apply min-w-0 bg-surface p-3 sm:p-4;
  overflow-wrap: anywhere;
}

</style>
