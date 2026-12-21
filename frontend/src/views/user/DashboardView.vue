<template>
  <AppLayout portal>
    <ClassicUserDashboard
      v-if="isClassic"
      v-model:start-date="startDate"
      v-model:end-date="endDate"
      v-model:granularity="granularity"
      :loading="loading"
      :stats="stats"
      :balance="user?.balance"
      :frozen-balance="user?.frozen_balance"
      :is-simple="authStore.isSimpleMode"
      :platform-quotas="platformQuotas"
      :quota-failed="quotaFailed"
      :loading-charts="loadingCharts"
      :loading-usage="loadingUsage"
      :incomplete="chartsIncomplete"
      :failed="chartsFailed"
      :section-errors="sectionErrors"
      :trend="trendData"
      :models="modelStats"
      :recent-failed="recentFailed"
      :recent-usage="recentUsage"
      @refresh="refreshAll"
    />
    <div v-else class="gateway-dashboard space-y-4">
      <header>
        <p class="text-sm text-ink-soft">{{ t('portal.usageSummary') }}</p>
      </header>
      <div v-if="loading" role="status" :aria-label="t('common.loading')" class="flex items-center justify-center py-12">
        <LoadingSpinner />
      </div>
      <template v-else>
        <nav v-if="stats && !authStore.isSimpleMode" class="panel flex flex-wrap items-center gap-4 p-4 text-sm" :aria-label="t('portal.steps')">
          <strong>{{ t('portal.steps') }}</strong>
          <RouterLink v-for="(step, index) in steps" :key="step.path" :to="step.path" class="flex items-center gap-2 font-medium text-signal hover:underline">
            <span class="grid h-6 w-6 place-items-center rounded-full bg-signal/10">{{ step.done == null ? '—' : step.done ? '✓' : index + 1 }}</span>{{ t('portal.' + step.key) }}
          </RouterLink>
          <RouterLink class="ml-auto text-signal" to="/docs">{{ t('portal.guide') }} ↗</RouterLink>
        </nav>
        <div v-if="quotaFailed" role="status" class="panel flex flex-wrap items-center justify-between gap-3 p-4 text-sm">
          {{ t('portal.quotaFailed') }}
          <button type="button" class="btn btn-secondary" @click="loadPlatformQuotas">{{ t('common.refresh') }}</button>
        </div>
        <div v-if="!stats" role="alert" class="panel flex flex-wrap items-center justify-between gap-3 p-5">
          {{ t('usage.statsUnavailable') }}
          <button type="button" class="btn btn-secondary" @click="loadStats">{{ t('common.refresh') }}</button>
        </div>
        <UserDashboardStats
          :stats="stats"
          :balance="user?.balance"
          :frozen-balance="user?.frozen_balance"
          :is-simple="authStore.isSimpleMode"
          :platform-quotas="platformQuotas"
        />
        <UserDashboardCharts
          class="portal-usage-charts"
          v-model:start-date="startDate"
          v-model:end-date="endDate"
          v-model:granularity="granularity"
          :loading="loadingCharts"
          :refreshing="loadingUsage"
          :incomplete="chartsIncomplete"
          :failed="chartsFailed"
          :section-errors="sectionErrors"
          :trend="trendData"
          :models="modelStats"
          :groups="groupStats"
          @refresh="loadRange"
        />
        <div v-if="recentFailed" role="alert" class="panel flex flex-wrap items-center justify-between gap-3 p-4 text-sm">
          {{ t('portal.recentFailed') }}
          <button type="button" class="btn btn-secondary" @click="loadRecent">{{ t('common.refresh') }}</button>
        </div>
        <UserDashboardRecentUsage v-else :show-all="!authStore.isSimpleMode" :data="recentUsage" :loading="loadingUsage" />
      </template>
    </div>
  </AppLayout>
</template>

<script setup lang="ts">
import { ref, computed, onMounted, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useAuthStore } from '@/stores/auth'
import { usageAPI, type UsageSectionErrors, type UserDashboardStats as UserStatsType } from '@/api/usage'
import AppLayout from '@/components/layout/AppLayout.vue'
import LoadingSpinner from '@/components/common/LoadingSpinner.vue'
import { isClassic } from '@/composables/useInterface'
import ClassicUserDashboard from '@/components/user/dashboard/ClassicUserDashboard.vue'
import UserDashboardStats from '@/components/user/dashboard/UserDashboardStats.vue'
import UserDashboardCharts from '@/components/user/dashboard/UserDashboardCharts.vue'
import UserDashboardRecentUsage from '@/components/user/dashboard/UserDashboardRecentUsage.vue'
import type { UsageLog, TrendDataPoint, ModelStat, GroupStat, PlatformQuotaItem } from '@/types'
import { getMyPlatformQuotas } from '@/api/user'
import { formatDateLocalInput } from '@/utils/format'
import { isUsageStatsIncomplete } from '@/utils/usageStatsAvailability'

const { t } = useI18n()
const authStore = useAuthStore()
const user = computed(() => authStore.user)
const stats = ref<UserStatsType | null>(null)
const steps = computed(() => {
  const requests = stats.value?.total_requests
  const firstRequest = requests == null ? null : requests > 0
  return [
    { key: 'keys', path: '/keys', done: !!stats.value?.active_api_keys },
    { key: 'first', path: '/docs?chapter=api', done: firstRequest },
    { key: 'check', path: '/usage', done: firstRequest && localStorage.getItem('sub2.reviewed.' + user.value?.id) === 'yes' }
  ]
})
const loading = ref(true)
const loadingUsage = ref(false)
const loadingCharts = ref(false)
const sectionErrors = ref<UsageSectionErrors>({})
const chartsFailed = ref(false)
const chartsIncomplete = ref(false)
const recentFailed = ref(false)
const quotaFailed = ref(false)
const trendData = ref<TrendDataPoint[]>([])
const modelStats = ref<ModelStat[]>([])
const groupStats = ref<GroupStat[]>([])
const recentUsage = ref<UsageLog[]>([])
const platformQuotas = ref<PlatformQuotaItem[] | null>(null)

const startDate = ref(formatDateLocalInput(new Date(Date.now() - 6 * 86400000)))
const endDate = ref(formatDateLocalInput(new Date()))
const granularity = ref<'day' | 'hour'>('day')
let chartRequest = 0
let recentRequest = 0

const loadStats = async () => {
  loading.value = true
  try {
    await authStore.refreshUser()
    stats.value = await usageAPI.getDashboardStats()
  } catch (error) {
    stats.value = null
    console.error('Failed to load dashboard stats:', error)
  } finally {
    loading.value = false
  }
}

async function loadCharts() {
  const request = ++chartRequest
  loadingCharts.value = true
  sectionErrors.value = {}
  chartsFailed.value = false
  chartsIncomplete.value = false
  const range = { start_date: startDate.value, end_date: endDate.value }
  try {
    const snapshot = await usageAPI.getDashboardSnapshotV2({ ...range, granularity: granularity.value, include_group_stats: true, allow_partial: true })
    if (request !== chartRequest) return
    sectionErrors.value = snapshot.section_errors ?? {}
    trendData.value = snapshot.trend ?? []
    modelStats.value = snapshot.models ?? []
    groupStats.value = snapshot.groups ?? []
  } catch (error) {
    if (request !== chartRequest) return
    chartsIncomplete.value = isUsageStatsIncomplete(error)
    chartsFailed.value = !chartsIncomplete.value
    trendData.value = []
    modelStats.value = []
    groupStats.value = []
  } finally {
    if (request === chartRequest) loadingCharts.value = false
  }
}

async function loadRecent() {
  const request = ++recentRequest
  loadingUsage.value = true
  recentFailed.value = false
  try {
    const res = await usageAPI.query({ start_date: startDate.value, end_date: endDate.value, page: 1, page_size: 5 })
    if (request === recentRequest) recentUsage.value = res.items
  } catch {
    if (request === recentRequest) recentFailed.value = true
  } finally {
    if (request === recentRequest) loadingUsage.value = false
  }
}

async function loadPlatformQuotas() {
  if (authStore.isSimpleMode) return
  quotaFailed.value = false
  try {
    const data = await getMyPlatformQuotas()
    platformQuotas.value = data.platform_quotas ?? []
  } catch {
    platformQuotas.value = null
    quotaFailed.value = true
  }
}

function loadRange() {
  void loadCharts()
  void loadRecent()
}

function refreshAll() {
  void loadStats()
  loadRange()
  void loadPlatformQuotas()
}

watch([startDate, endDate, granularity], ([start, end], [oldStart, oldEnd]) => {
  void loadCharts()
  if (start !== oldStart || end !== oldEnd) void loadRecent()
})
onMounted(refreshAll)
</script>

<style scoped>
/* The original chart controls predate the portal and share a single flex row. */
.portal-usage-charts :deep(.card:first-child > .flex > .flex) {
  min-width: 0;
  flex-wrap: wrap;
}
.portal-usage-charts :deep(.card.relative) {
  container-type: inline-size;
}
@container (max-width: 38rem) {
  .portal-usage-charts :deep(.card.relative > .flex-col) {
    flex-direction: column;
  }
  .portal-usage-charts :deep(.card.relative table :is(th, td) + :is(th, td)) {
    padding-left: 0.5rem;
  }
}
</style>
