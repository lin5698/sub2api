<template>
  <!-- Row 1: Core Stats -->
  <div class="grid grid-cols-2 gap-4 lg:grid-cols-4">
    <!-- Total API Keys -->
    <div class="card p-4">
      <div class="flex flex-wrap items-center gap-3 sm:flex-nowrap">
        <div class="rounded-lg bg-tax-blue-100 p-2 dark:bg-tax-blue-900/30">
          <Icon name="key" size="md" class="text-tax-blue-600 dark:text-tax-blue-400" :stroke-width="2" />
        </div>
        <div class="min-w-0 break-words">
          <p class="text-xs font-medium text-gray-500 dark:text-gray-400">
            {{ t('admin.dashboard.apiKeys') }}
          </p>
          <p class="text-xl font-bold text-gray-900 dark:text-on-signal">
            {{ stats.total_api_keys }}
          </p>
          <p class="text-xs text-tax-sage-600 dark:text-tax-sage-400">
            {{ stats.active_api_keys }} {{ t('common.active') }}
          </p>
        </div>
      </div>
    </div>

    <!-- Service Accounts -->
    <div class="card p-4">
      <div class="flex flex-wrap items-center gap-3 sm:flex-nowrap">
        <div class="rounded-lg bg-tax-plum-100 p-2 dark:bg-tax-plum-900/30">
          <Icon name="server" size="md" class="text-tax-plum-600 dark:text-tax-plum-400" :stroke-width="2" />
        </div>
        <div class="min-w-0 break-words">
          <p class="text-xs font-medium text-gray-500 dark:text-gray-400">
            {{ t('admin.dashboard.accounts') }}
          </p>
          <p class="text-xl font-bold text-gray-900 dark:text-on-signal">
            {{ stats.total_accounts }}
          </p>
          <p class="text-xs">
            <span class="text-tax-sage-600 dark:text-tax-sage-400"
              >{{ stats.normal_accounts }} {{ t('common.active') }}</span
            >
            <span v-if="stats.error_accounts > 0" class="ml-1 text-danger-500"
              >{{ stats.error_accounts }} {{ t('common.error') }}</span
            >
          </p>
        </div>
      </div>
    </div>

    <!-- Today Requests -->
    <div class="card p-4">
      <div class="flex flex-wrap items-center gap-3 sm:flex-nowrap">
        <div class="rounded-lg bg-tax-sage-100 p-2 dark:bg-tax-sage-900/30">
          <Icon name="chart" size="md" class="text-tax-sage-600 dark:text-tax-sage-400" :stroke-width="2" />
        </div>
        <div class="min-w-0 break-words">
          <p class="text-xs font-medium text-gray-500 dark:text-gray-400">
            {{ t('admin.dashboard.todayRequests') }}
          </p>
          <p class="text-xl font-bold text-gray-900 dark:text-on-signal">
            {{ formatNumber(usageAvailable('today') ? stats.today_requests : null) }}
          </p>
          <p class="text-xs text-gray-500 dark:text-gray-400">
            {{ t('common.total') }}: {{ formatNumber(usageAvailable('total') ? stats.total_requests : null) }}
          </p>
        </div>
      </div>
    </div>

    <!-- New Users Today -->
    <div class="card p-4">
      <div class="flex flex-wrap items-center gap-3 sm:flex-nowrap">
        <div class="rounded-lg bg-success-100 p-2 dark:bg-success-900/30">
          <Icon name="userPlus" size="md" class="text-success-600 dark:text-success-400" :stroke-width="2" />
        </div>
        <div class="min-w-0 break-words">
          <p class="text-xs font-medium text-gray-500 dark:text-gray-400">
            {{ t('admin.dashboard.users') }}
          </p>
          <p class="text-xl font-bold text-success-600 dark:text-success-400">
            +{{ stats.today_new_users }}
          </p>
          <p class="text-xs text-gray-500 dark:text-gray-400">
            {{ t('common.total') }}: {{ formatNumber(stats.total_users) }}
          </p>
        </div>
      </div>
    </div>
  </div>

  <!-- Row 2: Token Stats -->
  <div class="grid grid-cols-2 gap-4 lg:grid-cols-4">
    <div v-for="period in (['today', 'total'] as const)" :key="period" class="card p-4">
      <div class="flex flex-wrap items-center gap-3 sm:flex-nowrap">
        <div class="rounded-lg p-2" :class="period === 'today' ? 'bg-warning-100 dark:bg-warning-900/30' : 'bg-[#e0e7ff] dark:bg-[#312e81]/30'">
          <Icon :name="period === 'today' ? 'cube' : 'database'" size="md" :stroke-width="2"
            :class="period === 'today' ? 'text-warning-600 dark:text-warning-400' : 'text-[#4f46e5] dark:text-[#818cf8]'" />
        </div>
        <div class="min-w-0 break-words">
          <p class="text-xs font-medium text-gray-500 dark:text-gray-400">
            {{ t(period === 'today' ? 'admin.dashboard.todayTokens' : 'admin.dashboard.totalTokens') }}
          </p>
          <p :data-testid="period === 'total' ? 'total-tokens' : undefined" class="text-xl font-bold text-gray-900 dark:text-on-signal">
            {{ formatTokens(usageAvailable(period) ? stats[`${period}_tokens`] : null) }}
          </p>
          <p v-if="usageAvailable(period)" class="text-xs">
            <span class="text-tax-sage-600 dark:text-tax-sage-400" :title="t('admin.dashboard.actual')">
              {{ formatUsageCost(stats[`${period}_actual_cost`]) }}
            </span>
            <span class="text-gray-400 dark:text-gray-500"> / </span>
            <span class="text-tax-clay-500 dark:text-tax-clay-400" :title="t('admin.dashboard.accountCost')">
              {{ formatUsageCost(stats[`${period}_account_cost`], true) }}
            </span>
            <span class="text-gray-400 dark:text-gray-500"> / </span>
            <span class="text-gray-400 dark:text-gray-500" :title="t('admin.dashboard.standard')">
              {{ formatUsageCost(stats[`${period}_cost`]) }}
            </span>
          </p>
          <p v-else class="text-xs text-warning-700 dark:text-warning-300">{{ t('admin.dashboard.unavailable') }}</p>
        </div>
      </div>
    </div>

    <!-- Performance (RPM/TPM) -->
    <div class="card p-4">
      <div class="flex flex-wrap items-center gap-3 sm:flex-nowrap">
        <div class="rounded-lg bg-lilac-100 p-2 dark:bg-lilac-900/30">
          <Icon name="bolt" size="md" class="text-lilac-600 dark:text-lilac-400" :stroke-width="2" />
        </div>
        <div class="min-w-0 break-words sm:flex-1">
          <p class="text-xs font-medium text-gray-500 dark:text-gray-400">
            {{ t('admin.dashboard.performance') }} · {{ t('admin.dashboard.performanceWindow') }}
          </p>
          <div class="flex flex-wrap items-baseline gap-x-2">
            <p class="text-xl font-bold text-gray-900 dark:text-on-signal">
              {{ formatTokens(usageAvailable('performance') ? stats.rpm : null) }}
            </p>
            <span class="text-xs text-gray-500 dark:text-gray-400">RPM</span>
          </div>
          <div class="flex flex-wrap items-baseline gap-x-2">
            <p class="text-sm font-semibold text-lilac-600 dark:text-lilac-400">
              {{ formatTokens(usageAvailable('performance') ? stats.tpm : null) }}
            </p>
            <span class="text-xs text-gray-500 dark:text-gray-400">TPM</span>
          </div>
        </div>
      </div>
    </div>

    <!-- Avg Response Time -->
    <div class="card p-4">
      <div class="flex flex-wrap items-center gap-3 sm:flex-nowrap">
        <div class="rounded-lg bg-[#ffe4e6] p-2 dark:bg-[#881337]/30">
          <Icon name="clock" size="md" class="text-[#e11d48] dark:text-[#fb7185]" :stroke-width="2" />
        </div>
        <div class="min-w-0 break-words">
          <p class="text-xs font-medium text-gray-500 dark:text-gray-400">
            {{ t('usageCoverage.averageAllTime') }}
          </p>
          <p class="text-xl font-bold text-gray-900 dark:text-on-signal">
            {{ formatDuration(usageAvailable('total') ? stats.average_duration_ms : null) }}
          </p>
          <p class="text-xs text-gray-500 dark:text-gray-400">
            {{ formatNumber(usageAvailable('today') ? stats.active_users : null) }} {{ t('usageCoverage.activeToday') }}
          </p>
          <p class="text-xs text-gray-500 dark:text-gray-400">
            {{ formatNumber(usageAvailable('hourly') ? stats.hourly_active_users : null) }} {{ t('usageCoverage.activeThisHour') }}
          </p>
        </div>
      </div>
    </div>
  </div>

  <!-- Quick Actions -->
  <div class="card p-4">
    <div class="mb-3 flex items-center justify-between">
      <h2 class="text-sm font-semibold text-gray-900 dark:text-on-signal">
        {{ t('admin.dashboard.quickActions') }}
      </h2>
    </div>
    <div class="grid grid-cols-1 gap-3 md:grid-cols-2">
      <button
        v-if="canUseBatchImage"
        type="button"
        class="group flex items-center gap-3 rounded-lg bg-gray-50 p-3 text-left transition-colors hover:bg-[#f0f9ff] dark:bg-dark-800/50 dark:hover:bg-[#0c4a6e]/20"
        @click="router.push('/batch-image')"
      >
        <span class="flex h-10 w-10 flex-shrink-0 items-center justify-center rounded-lg bg-[#e0f2fe] text-[#0284c7] dark:bg-[#0c4a6e]/30 dark:text-[#38bdf8]">
          <Icon name="sparkles" size="md" :stroke-width="2" />
        </span>
        <span class="min-w-0 flex-1">
          <span class="block text-sm font-medium text-gray-900 dark:text-on-signal">
            {{ t('admin.dashboard.batchImage') }}
          </span>
          <span class="block text-xs text-gray-500 dark:text-gray-400">
            {{ t('admin.dashboard.batchImageDesc') }}
          </span>
        </span>
        <Icon name="chevronRight" size="sm" class="text-gray-400 group-hover:text-[#0ea5e9]" />
      </button>
      <button
        type="button"
        class="group flex items-center gap-3 rounded-lg bg-gray-50 p-3 text-left transition-colors hover:bg-success-50 dark:bg-dark-800/50 dark:hover:bg-success-900/20"
        @click="router.push('/admin/groups')"
      >
        <span class="flex h-10 w-10 flex-shrink-0 items-center justify-center rounded-lg bg-success-100 text-success-600 dark:bg-success-900/30 dark:text-success-400">
          <Icon name="grid" size="md" :stroke-width="2" />
        </span>
        <span class="min-w-0 flex-1">
          <span class="block text-sm font-medium text-gray-900 dark:text-on-signal">
            {{ t('admin.dashboard.groupPricing') }}
          </span>
          <span class="block text-xs text-gray-500 dark:text-gray-400">
            {{ t('admin.dashboard.groupPricingDesc') }}
          </span>
        </span>
        <Icon name="chevronRight" size="sm" class="text-gray-400 group-hover:text-success-500" />
      </button>
    </div>
  </div>
</template>

<script setup lang="ts">
import { onMounted } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRouter } from 'vue-router'
import Icon from '@/components/icons/Icon.vue'
import { useBatchImageAccess } from '@/composables/useBatchImageAccess'
import type { DashboardStats } from '@/types'

defineProps<{
  stats: DashboardStats
  usageAvailable: (section: 'total' | 'today' | 'hourly' | 'performance') => boolean
  formatTokens: (value: number | null) => string
  formatNumber: (value: number | null) => string
  formatUsageCost: (value: number | null, usd?: boolean) => string
  formatDuration: (ms: number | null) => string
}>()

const { t } = useI18n()
const router = useRouter()
const { canUseBatchImage, refreshBatchImageAccess } = useBatchImageAccess()
onMounted(() => { void refreshBatchImageAccess() })
</script>
