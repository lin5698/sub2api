<template>
  <AppLayout>
    <div class="space-y-6">
      <UsageStatsCards v-if="usageStats && canShowTotals && !endpointStatsLoading" :stats="usageStats" />
      <p v-else-if="!issues.stats && canShowTotals" class="card p-4 text-sm text-ink-soft" role="status">
        {{ endpointStatsLoading ? t('common.loading') : t('usage.statsUnavailable') }}
      </p>
      <!-- Charts Section -->
      <div class="space-y-4">
        <div class="card p-4">
          <div class="flex flex-wrap items-center gap-4">
            <div class="flex items-center gap-2">
              <span class="text-sm font-medium text-ink-soft">{{ t('admin.dashboard.timeRange') }}:</span>
              <DateRangePicker
                v-model:start-date="startDate"
                v-model:end-date="endDate"
                :applied-preset="appliedPreset"
                :exact-range="exactRange"
                @change="onDateRangeChange"
              />
            </div>
            <div class="ml-auto flex items-center gap-2">
              <span class="text-sm font-medium text-ink-soft">{{ t('admin.dashboard.granularity') }}:</span>
              <div class="w-28">
                <Select v-model="granularity" :options="granularityOptions" @change="loadChartData" />
              </div>
            </div>
          </div>
        </div>
        <UsageCoverageNotice v-if="coverage" scope="usage" :coverage="coverage" :rolling-hours="rollingHours"
          :selectable="canSelectSegment" @select="selectSegment" />
        <p v-else-if="local" class="text-sm text-ink-soft">{{ t('usageCoverage.localLabel') }}</p>
        <UsageStatsIncompleteNotice v-else-if="incomplete" />
        <div class="grid grid-cols-1 gap-6 lg:grid-cols-2">
          <ModelDistributionChart
            :local="local"
            v-if="canShowTotals && modelStatsError !== 'incomplete'"
            :key="`models-${statsReqSeq}`"
            @coverage-change="issues.breakdown = $event"
            v-model:source="modelDistributionSource"
            v-model:metric="modelDistributionMetric"
            :model-stats="requestedModelStats"
            :upstream-model-stats="upstreamModelStats"
            :mapping-model-stats="mappingModelStats"
            :loading="modelStatsLoading"
            :show-source-toggle="true"
            :show-metric-toggle="true"
            :start-date="filters.start_date"
            :end-date="filters.end_date"
            :filters="breakdownFilters"
          >
            <template v-if="modelStatsError" #unavailable>
              <p role="status">{{ t('usage.statsUnavailable') }}</p>
            </template>
          </ModelDistributionChart>
          <p v-if="chartsFailed && !chartsLoading" class="card p-4 text-sm text-ink-soft" role="status">{{ t('usage.statsUnavailable') }}</p>
          <GroupDistributionChart
            :local="local"
            v-else-if="!groupsUnavailable && canShowTotals"
            :key="`groups-${statsReqSeq}`"
            @coverage-change="issues.breakdown = $event"
            v-model:metric="groupDistributionMetric"
            :group-stats="groupStats"
            :loading="chartsLoading"
            :show-metric-toggle="true"
            :start-date="filters.start_date"
            :end-date="filters.end_date"
            :filters="breakdownFilters"
          />
        </div>
        <div class="grid grid-cols-1 gap-6 lg:grid-cols-2">
          <EndpointDistributionChart
            :local="local"
            v-if="canShowTotals && (endpointStatsLoading || usageStats)"
            :key="statsReqSeq"
            @coverage-change="issues.breakdown = $event"
            v-model:source="endpointDistributionSource"
            v-model:metric="endpointDistributionMetric"
            :endpoint-stats="inboundEndpointStats"
            :upstream-endpoint-stats="upstreamEndpointStats"
            :endpoint-path-stats="endpointPathStats"
            :loading="endpointStatsLoading"
            :show-source-toggle="true"
            :show-metric-toggle="true"
            :title="t('usage.endpointDistribution')"
            :start-date="filters.start_date"
            :end-date="filters.end_date"
            :filters="breakdownFilters"
          />
          <TokenUsageTrend v-if="!chartsFailed && !trendUnavailable && canShowTrend" exclude-probes
            :trend-data="trendData" :loading="chartsLoading" :coverage="trendCoverage" :granularity="granularity"
            :class="{ 'lg:col-span-2': !canShowTotals }" />
        </div>
      </div>
      <!-- 明细区：tab 栏 + 筛选 + 内容收进同一张卡片，消除割裂感 -->
      <div class="card">
        <div class="flex flex-wrap items-center border-b border-gray-200 px-2 dark:border-dark-700 sm:px-4">
          <button
            v-for="tab in detailTabs"
            :key="tab.key"
            type="button"
            data-testid="usage-detail-tab"
            class="-mb-px inline-flex items-center gap-1.5 border-b-2 px-3 py-3 text-sm font-medium transition-colors sm:px-4"
            :class="activeTab === tab.key
              ? 'border-primary-500 text-primary-600 dark:text-primary-400'
              : 'border-transparent text-ink-faint hover:border-gray-300 hover:text-gray-700 dark:text-ink-soft dark:hover:border-dark-500 dark:hover:text-ink'"
            @click="switchTab(tab.key)"
          >
            <Icon :name="tab.icon" size="sm" />
            {{ tab.label }}
          </button>
        </div>

        <UsageFilters v-model="filters" ref="usageFiltersRef" flat :mode="activeTab" class="border-b border-rule/50" :start-date="startDate" :end-date="endDate" :exporting="exportDisabled" :model-options="modelNameOptions" @change="applyFilters" @refresh="refreshData" @reset="resetFilters" @cleanup="openCleanupDialog" @export="exportToExcel">
          <template #after-reset>
            <div v-if="activeTab !== 'ranking'" class="relative" ref="columnDropdownRef">
              <button
                data-testid="usage-column-settings"
                @click="showColumnDropdown = !showColumnDropdown"
                class="btn btn-secondary px-2 md:px-3"
                :title="t('admin.users.columnSettings')"
              >
                <svg class="h-4 w-4 md:mr-1.5" fill="none" stroke="currentColor" viewBox="0 0 24 24" stroke-width="1.5">
                  <path stroke-linecap="round" stroke-linejoin="round" d="M9 4.5v15m6-15v15m-10.875 0h15.75c.621 0 1.125-.504 1.125-1.125V5.625c0-.621-.504-1.125-1.125-1.125H4.125C3.504 4.5 3 5.004 3 5.625v12.75c0 .621.504 1.125 1.125 1.125z" />
                </svg>
                <span class="hidden md:inline">{{ t('admin.users.columnSettings') }}</span>
              </button>
              <div
                v-if="showColumnDropdown"
                class="absolute right-0 top-full z-50 mt-1 max-h-80 w-48 overflow-y-auto rounded-lg border border-rule bg-white py-1 dark:border-dark-600 dark:bg-dark-800"
              >
                <button
                  v-for="col in currentToggleableColumns"
                  :key="col.key"
                  :data-testid="`usage-column-toggle-${col.key}`"
                  @click="toggleCurrentColumn(col.key)"
                  class="flex w-full items-center justify-between px-4 py-2 text-left text-sm text-gray-700 hover:bg-gray-100 dark:text-ink-soft dark:hover:bg-dark-700"
                >
                  <span>{{ col.label }}</span>
                  <Icon
                    v-if="isCurrentColumnVisible(col.key)"
                    name="check"
                    size="sm"
                    class="text-primary-500"
                    :stroke-width="2"
                  />
                </button>
              </div>
            </div>
          </template>
        </UsageFilters>
        <p v-if="billingReviewUntil && activeTab === 'usage'" role="status" class="px-4 py-2 text-right text-sm text-ink-soft sm:px-6">
          {{ t('usageCoverage.billingExportPending') }}
        </p>

        <div v-show="activeTab === 'usage'" class="overflow-hidden rounded-b-2xl">
          <UsageTable
            flat
            :data="usageLogs"
            :loading="loading"
            :columns="visibleColumns"
            :server-side-sort="true"
            :default-sort-key="'created_at'"
            :default-sort-order="'desc'"
            @sort="handleSort"
            @userClick="handleUserClick"
            @ipGeoBatchFailed="handleIpGeoBatchFailed"
          />
          <Pagination v-if="pagination.total > 0" :page="pagination.page" :total="pagination.total" :page-size="pagination.page_size" @update:page="handlePageChange" @update:pageSize="handlePageSizeChange" />
        </div>
        <div v-show="activeTab === 'errors'" class="overflow-hidden rounded-b-2xl">
          <OpsErrorLogTable
            flat
            :rows="errRows" :total="errTotal" :loading="errLoading"
            :page="errPage" :page-size="errPageSize"
            :visible-column-keys="errVisibleColumnKeys"
            user-clickable
            @userClick="handleUserClick"
            @openErrorDetail="openError"
            @sort="onErrSort"
            @update:page="onErrPage"
            @update:pageSize="onErrPageSize"
            @ipGeoBatchFailed="handleIpGeoBatchFailed" />
        </div>
        <!-- 懒挂载：首次切到该 tab 才请求排行数据，之后随筛选自动刷新 -->
        <div v-if="rankingMounted" v-show="activeTab === 'ranking'" class="overflow-hidden rounded-b-2xl">
          <UserTokenRanking
            v-if="local || !incomplete"
            ref="rankingRef"
            :local="local"
            :start-date="filters.start_date"
            :end-date="filters.end_date"
            :filters="breakdownFilters"
            :model="filters.model"
            @select-user="handleRankingSelectUser"
            @incomplete="reportIncomplete('ranking', $event)"
          />
          <p v-else class="p-4 text-sm text-ink-soft">{{ t('admin.dashboard.unavailable') }}</p>
        </div>
      </div>
      <OpsErrorDetailModal v-model:show="showErrorModal" :error-id="selectedErrorId" :error-type="'request'" />
    </div>
  </AppLayout>
  <UsageExportProgress :show="exportProgress.show" :progress="exportProgress.progress" :current="exportProgress.current" :total="exportProgress.total" :estimated-time="exportProgress.estimatedTime" @cancel="cancelExport" />
  <UsageCleanupDialog
    :show="cleanupDialogVisible"
    :filters="filters"
    :start-date="startDate"
    :end-date="endDate"
    @close="cleanupDialogVisible = false"
  />
  <!-- Balance history modal triggered from usage table user click -->
  <UserBalanceHistoryModal
    :show="showBalanceHistoryModal"
    :user="balanceHistoryUser"
    :hide-actions="true"
    @close="showBalanceHistoryModal = false; balanceHistoryUser = null"
  />
</template>

<script setup lang="ts">
import { ref, reactive, computed, onMounted, onUnmounted, watch } from 'vue'
import { customerCreditHeader } from '@/utils/billingCredits'
import { storedCreditSnapshot, usageRoutingExport } from '@/utils/usageBillingSnapshot'
import { accountStatsExportValue } from '@/utils/accountStatsDisplay'
import { useI18n } from 'vue-i18n'
import { saveAs } from 'file-saver'
import { useRoute } from 'vue-router'
import { useAppStore } from '@/stores/app'; import { adminAPI } from '@/api/admin'; import { adminUsageAPI } from '@/api/admin/usage'
import { getPersistedPageSize } from '@/composables/usePersistedPageSize'
import { formatReasoningEffort } from '@/utils/format'
import { resolveUsageRequestType, requestTypeToLegacyStream } from '@/utils/usageRequestType'
import AppLayout from '@/components/layout/AppLayout.vue'; import Pagination from '@/components/common/Pagination.vue'; import Select from '@/components/common/Select.vue'; import DateRangePicker from '@/components/common/DateRangePicker.vue'
import UsageStatsCards from '@/components/admin/usage/UsageStatsCards.vue'; import UsageFilters from '@/components/admin/usage/UsageFilters.vue'
import { formatCacheHitRate, formatDeliveryRate, formatUsageOutputRate } from '@/utils/latencyHealth'
import UsageTable from '@/components/admin/usage/UsageTable.vue'; import UsageExportProgress from '@/components/admin/usage/UsageExportProgress.vue'
import UserTokenRanking from '@/components/admin/usage/UserTokenRanking.vue'
import UsageCleanupDialog from '@/components/admin/usage/UsageCleanupDialog.vue'
import UserBalanceHistoryModal from '@/components/admin/user/UserBalanceHistoryModal.vue'
import OpsErrorLogTable from '@/views/admin/ops/components/OpsErrorLogTable.vue'
import OpsErrorDetailModal from '@/views/admin/ops/components/OpsErrorDetailModal.vue'
import { listErrorLogs } from '@/api/admin/ops'
import type { OpsErrorLog } from '@/api/admin/ops'
import ModelDistributionChart from '@/components/charts/ModelDistributionChart.vue'; import GroupDistributionChart from '@/components/charts/GroupDistributionChart.vue'; import TokenUsageTrend from '@/components/charts/TokenUsageTrend.vue'
import EndpointDistributionChart from '@/components/charts/EndpointDistributionChart.vue'
import Icon from '@/components/icons/Icon.vue'
import UsageStatsIncompleteNotice from '@/components/common/UsageStatsIncompleteNotice.vue'
import UsageCoverageNotice from '@/components/common/UsageCoverageNotice.vue'
import { useRollingUsageRefresh, useUsageRecordCoverage, usageExportRange } from '@/views/useUsageRecordCoverage'
import { canSelectSegment, coveredRange } from './usageCoverageRange'
import type { UsageCoverageSegment } from '@/types'
import { isUsageStatsIncomplete } from '@/utils/usageStatsAvailability'
import type { AdminUsageLog, TrendDataPoint, ModelStat, GroupStat, EndpointStat, AdminUser } from '@/types'; import type { AdminUsageStatsResponse, AdminUsageQueryParams } from '@/api/admin/usage'

const { t } = useI18n()
const appStore = useAppStore()
type DistributionMetric = 'tokens' | 'actual_cost'
type EndpointSource = 'inbound' | 'upstream' | 'path'
type ModelDistributionSource = 'requested' | 'upstream' | 'mapping'
const route = useRoute()
const usageStats = ref<AdminUsageStatsResponse | null>(null); const usageLogs = ref<AdminUsageLog[]>([]); const loading = ref(false); const exporting = ref(false)
const trendData = ref<TrendDataPoint[]>([]); const requestedModelStats = ref<ModelStat[]>([]); const upstreamModelStats = ref<ModelStat[]>([]); const mappingModelStats = ref<ModelStat[]>([]); const groupStats = ref<GroupStat[]>([]); const chartsLoading = ref(true); const modelStatsLoading = ref(false); const granularity = ref<'day' | 'hour'>('hour')
const chartsFailed = ref(false)
const { issues, coverage, trendCoverage, local, incomplete, billingReviewUntil, exportBlocked, canShowTotals, canShowTrend, reportIncomplete, recordSnapshot } = useUsageRecordCoverage(usageStats)
const trendUnavailable = ref(false)
const groupsUnavailable = ref(false)
const modelStatsError = ref<'incomplete' | 'failed' | null>(null)
const modelDistributionMetric = ref<DistributionMetric>('tokens')
const modelDistributionSource = ref<ModelDistributionSource>('requested')
const loadedModelSources = reactive<Record<ModelDistributionSource, boolean>>({
  requested: false,
  upstream: false,
  mapping: false,
})
const groupDistributionMetric = ref<DistributionMetric>('tokens')
const endpointDistributionMetric = ref<DistributionMetric>('tokens')
const endpointDistributionSource = ref<EndpointSource>('inbound')
const inboundEndpointStats = ref<EndpointStat[]>([])
const upstreamEndpointStats = ref<EndpointStat[]>([])
const endpointPathStats = ref<EndpointStat[]>([])
const endpointStatsLoading = ref(false)
const exportDisabled = computed(() =>
  exporting.value || loading.value || endpointStatsLoading.value || chartsLoading.value || exportBlocked.value
)
let abortController: AbortController | null = null; let exportAbortController: AbortController | null = null
let chartReqSeq = 0
// Refresh invalidates expanded rows and pending drill-downs, even on the same dates.
const statsReqSeq = ref(0)
let modelStatsReqSeq = 0
// Source changes can supersede a chart request while its filter options are still needed.
let pendingRequestedSeq = 0
const exportProgress = reactive({ show: false, progress: 0, current: 0, total: 0, estimatedTime: '' })
const cleanupDialogVisible = ref(false)
// Balance history modal state
const showBalanceHistoryModal = ref(false)
const balanceHistoryUser = ref<AdminUser | null>(null)

const modelNameOptions = computed(() => {
  const names = new Set(requestedModelStats.value.map((m) => m.model).filter(Boolean))
  if (filters.value.model) names.add(filters.value.model)
  return Array.from(names).sort()
})

const handleUserClick = async (userId: number) => {
  try {
    const user = await adminAPI.users.getById(userId, true)
    balanceHistoryUser.value = user
    showBalanceHistoryModal.value = true
  } catch {
    appStore.showError(t('admin.usage.failedToLoadUser'))
  }
}

// Drill down from the per-user token ranking: scope the whole usage view to
// that user and jump to the usage-detail tab so the drill-down is visible.
const handleRankingSelectUser = (userId: number, email: string) => {
  filters.value = { ...filters.value, user_id: userId }
  usageFiltersRef.value?.setUserKeyword?.(email || '')
  activeTab.value = 'usage'
  applyFilters()
}

const granularityOptions = computed(() => [{ value: 'day', label: t('admin.dashboard.day') }, { value: 'hour', label: t('admin.dashboard.hour') }])
// Use local timezone to avoid UTC timezone issues
const formatLD = (d: Date) => {
  const year = d.getFullYear()
  const month = String(d.getMonth() + 1).padStart(2, '0')
  const day = String(d.getDate()).padStart(2, '0')
  return `${year}-${month}-${day}`
}
const getLast24HoursRangeDates = (): { start: string; end: string } => {
  const end = new Date()
  const start = new Date(end.getTime() - 24 * 60 * 60 * 1000)
  return {
    start: formatLD(start),
    end: formatLD(end)
  }
}
const getGranularityForRange = (start: string, end: string): 'day' | 'hour' => {
  const startTime = new Date(`${start}T00:00:00`).getTime()
  const endTime = new Date(`${end}T00:00:00`).getTime()
  const daysDiff = Math.ceil((endTime - startTime) / (1000 * 60 * 60 * 24))
  return daysDiff <= 1 ? 'hour' : 'day'
}
const defaultRange = getLast24HoursRangeDates()
const startDate = ref(defaultRange.start); const endDate = ref(defaultRange.end)
const filters = ref<AdminUsageQueryParams>({ user_id: undefined, model: undefined, group_id: undefined, request_type: undefined, native_compaction_v2: null, billing_type: null, start_date: startDate.value, end_date: endDate.value })
const appliedPreset = ref<string | null>(null)
const rollingHours = ref<24 | 168>()
const exactRange = computed(() => {
  const { start_time, end_time } = filters.value
  return !rollingHours.value && start_time && end_time ? { start_time, end_time } : undefined
})
const queryRange = computed(() => {
  const { start_time, end_time, start_date, end_date } = filters.value
  return start_time || end_time ? { start_time, end_time } : { start_date, end_date }
})
const chartFilters = computed(() => {
  const { user_id, api_key_id, account_id, group_id, model, request_type, native_compaction_v2,
    billing_type, billing_mode, upstream_model_mismatch } = filters.value
  const stream = request_type ? requestTypeToLegacyStream(request_type) : filters.value.stream
  return { ...queryRange.value, user_id, api_key_id, account_id, group_id, model, request_type,
    stream: stream ?? undefined, native_compaction_v2, billing_type, billing_mode, upstream_model_mismatch }
})
const breakdownFilters = computed(() => {
  // The clicked model (possibly upstream) and the page's requested model are independent.
  const { model, ...rest } = chartFilters.value
  return Object.fromEntries(Object.entries({ ...rest, requested_model: model }).filter(([, value]) => value != null))
})
const pagination = reactive({ page: 1, page_size: getPersistedPageSize(), total: 0 })
const sortState = reactive({
  sort_by: 'created_at',
  sort_order: 'desc' as 'asc' | 'desc'
})

const getSingleQueryValue = (value: string | null | Array<string | null> | undefined): string | undefined => {
  if (Array.isArray(value)) return value.find((item): item is string => typeof item === 'string' && item.length > 0)
  return typeof value === 'string' && value.length > 0 ? value : undefined
}

const getNumericQueryValue = (value: string | null | Array<string | null> | undefined): number | undefined => {
  const raw = getSingleQueryValue(value)
  if (!raw) return undefined
  const parsed = Number(raw)
  return Number.isFinite(parsed) ? parsed : undefined
}

const applyRouteQueryFilters = () => {
  const queryStartDate = getSingleQueryValue(route.query.start_date)
  const queryEndDate = getSingleQueryValue(route.query.end_date)
  const queryUserId = getNumericQueryValue(route.query.user_id)
  const startTime = getSingleQueryValue(route.query.start_time)
  const endTime = getSingleQueryValue(route.query.end_time)
  if (startTime || endTime) {
    if (startTime) startDate.value = formatLD(new Date(startTime))
    if (endTime) endDate.value = formatLD(new Date(endTime))
    if (startTime && endTime) {
      const hours = (Date.parse(endTime) - Date.parse(startTime)) / (60 * 60 * 1000)
      appliedPreset.value = hours === 24 ? 'last24Hours' : hours === 168 ? '7days' : null
      granularity.value = hours <= 24 ? 'hour' : 'day'
    }
    filters.value = {
      ...filters.value, user_id: queryUserId, start_time: startTime, end_time: endTime,
      start_date: undefined, end_date: undefined
    }
    return
  }

  if (queryStartDate) {
    startDate.value = queryStartDate
  }
  if (queryEndDate) {
    endDate.value = queryEndDate
  }

  filters.value = {
    ...filters.value,
    user_id: queryUserId,
    start_date: startDate.value,
    end_date: endDate.value
  }
  granularity.value = getGranularityForRange(startDate.value, endDate.value)
}

const loadRouteUserFilterLabel = async () => {
  const requestedUserId = filters.value.user_id
  if (!requestedUserId) return
  const userSearchRevision = usageFiltersRef.value?.getUserSearchRevision?.()

  const routeUserFilterIsCurrent = () => (
    filters.value.user_id === requestedUserId
    && usageFiltersRef.value?.getUserSearchRevision?.() === userSearchRevision
  )

  try {
    const user = await adminAPI.users.getById(requestedUserId, true)
    if (!routeUserFilterIsCurrent()) return
    usageFiltersRef.value?.setUserKeyword?.(user.email || String(requestedUserId))
  } catch {
    if (!routeUserFilterIsCurrent()) return
    usageFiltersRef.value?.setUserKeyword?.(String(requestedUserId))
  }
}

const updateRollingWindow = (hours: 24 | 168) => {
  const end = new Date()
  const start = new Date(end.getTime() - hours * 3_600_000)
  startDate.value = formatLD(start)
  endDate.value = formatLD(end)
  filters.value = {
    ...filters.value, start_time: start.toISOString(), end_time: end.toISOString(),
    start_date: undefined, end_date: undefined
  }
}

const selectSegment = (segment: UsageCoverageSegment) => {
  const range = coveredRange(segment)
  appliedPreset.value = null
  rollingHours.value = undefined
  startDate.value = range.startDate
  endDate.value = range.endDate
  granularity.value = range.granularity
  filters.value = {
    ...filters.value, start_time: range.exactRange?.start_time, end_time: range.exactRange?.end_time,
    start_date: range.exactRange ? undefined : range.startDate,
    end_date: range.exactRange ? undefined : range.endDate
  }
  applyFilters()
}

const onDateRangeChange = (range: { startDate: string; endDate: string; preset: string | null }) => {
  startDate.value = range.startDate
  endDate.value = range.endDate
  appliedPreset.value = range.preset
  if (range.preset === 'last24Hours' || range.preset === '7days') {
    rollingHours.value = range.preset === '7days' ? 168 : 24
    updateRollingWindow(rollingHours.value)
    granularity.value = rollingHours.value === 24 ? 'hour' : 'day'
  } else {
    rollingHours.value = undefined
    filters.value = {
      ...filters.value, start_date: range.startDate, end_date: range.endDate,
      start_time: undefined, end_time: undefined
    }
    granularity.value = getGranularityForRange(range.startDate, range.endDate)
  }
  applyFilters()
}

const buildUsageListParams = (
  page: number,
  pageSize: number,
  exactTotal: boolean
): AdminUsageQueryParams => {
  const requestType = filters.value.request_type
  const legacyStream = requestType ? requestTypeToLegacyStream(requestType) : filters.value.stream
  return {
    page,
    page_size: pageSize,
    exact_total: exactTotal,
    ...filters.value,
    stream: legacyStream === null ? undefined : legacyStream,
    sort_by: sortState.sort_by,
    sort_order: sortState.sort_order
  }
}

const loadLogs = async () => {
  abortController?.abort(); const c = new AbortController(); abortController = c; loading.value = true
  usageLogs.value = []
  pagination.total = 0
  issues.list = undefined
  try {
    const res = await adminAPI.usage.list(
      buildUsageListParams(pagination.page, pagination.page_size, false),
      { signal: c.signal }
    )
    if(!c.signal.aborted) { usageLogs.value = res.items; pagination.total = res.total }
  } catch (error) {
    if (c.signal.aborted || reportIncomplete('list', error)) return
    console.error('Failed to load usage logs:', error)
    appStore.showError(t('usage.failedToLoad'))
  } finally {
    if (abortController === c) loading.value = false
  }
}
const loadStats = async (force = false) => {
  const seq = ++statsReqSeq.value
  usageStats.value = null
  issues.stats = undefined
  issues.export = undefined
  issues.ranking = undefined
  issues.breakdown = undefined
  endpointStatsLoading.value = true
  try {
    const requestType = filters.value.request_type
    const legacyStream = requestType ? requestTypeToLegacyStream(requestType) : filters.value.stream
    const s = await adminAPI.usage.getStats({
      ...filters.value,
      stream: legacyStream === null ? undefined : legacyStream,
      ...(force ? { nocache: 1 } : {}),
    })
    if (seq !== statsReqSeq.value) return
    usageStats.value = s
    inboundEndpointStats.value = s.endpoints || []
    upstreamEndpointStats.value = s.upstream_endpoints || []
    endpointPathStats.value = s.endpoint_paths || []
  } catch (error) {
    if (seq !== statsReqSeq.value) return
    if (!reportIncomplete('stats', error)) console.error('Failed to load usage stats:', error)
    usageStats.value = null
    inboundEndpointStats.value = []
    upstreamEndpointStats.value = []
    endpointPathStats.value = []
  } finally {
    if (seq === statsReqSeq.value) endpointStatsLoading.value = false
  }
}

// 失效模型统计缓存:仅标记需要重取,保留旧数据直到新数据到达(避免刷新时图表闪空)。
const invalidateModelStatsCache = () => {
  pendingRequestedSeq = 0
  loadedModelSources.requested = false
  loadedModelSources.upstream = false
  loadedModelSources.mapping = false
}

const needsRequestedModels = () =>
  modelDistributionSource.value !== 'requested' && !loadedModelSources.requested && !pendingRequestedSeq
const loadModelStats = async (source: ModelDistributionSource, force = false) => {
  const seq = ++modelStatsReqSeq
  issues.models = undefined
  modelStatsError.value = null
  if (!force && loadedModelSources[source]) {
    modelStatsLoading.value = false
    return
  }

  modelStatsLoading.value = true
  if (source === 'requested') pendingRequestedSeq = seq
  try {
    const response = await adminAPI.dashboard.getModelStats({ ...chartFilters.value, model_source: source })

    if (seq !== modelStatsReqSeq && seq !== pendingRequestedSeq) return

    const models = response.models || []
    if (source === 'requested') {
      requestedModelStats.value = models
    } else if (source === 'upstream') {
      upstreamModelStats.value = models
    } else {
      mappingModelStats.value = models
    }
    loadedModelSources[source] = true
  } catch (error) {
    if (seq !== modelStatsReqSeq) return
    modelStatsError.value = reportIncomplete('models', error) ? 'incomplete' : 'failed'
    if (modelStatsError.value === 'failed') console.error('Failed to load model stats:', error)
    if (source === 'requested') {
      requestedModelStats.value = []
    } else if (source === 'upstream') {
      upstreamModelStats.value = []
    } else {
      mappingModelStats.value = []
    }
    loadedModelSources[source] = false
  } finally {
    if (seq === pendingRequestedSeq) pendingRequestedSeq = 0
    if (seq === modelStatsReqSeq) modelStatsLoading.value = false
  }
}

const loadChartData = async () => {
  const seq = ++chartReqSeq
  const includeRequestedModels = needsRequestedModels()
  recordSnapshot()
  chartsLoading.value = true
  trendData.value = []
  groupStats.value = []
  try {
    const snapshot = await adminAPI.dashboard.getSnapshotV2({
      ...chartFilters.value,
      granularity: granularity.value,
      include_stats: false,
      include_trend: true,
      include_model_stats: includeRequestedModels,
      include_group_stats: true,
      include_users_trend: false
    })
    if (seq !== chartReqSeq) return
    if (includeRequestedModels && needsRequestedModels() && !snapshot.unavailable_sections?.includes('models')) {
      requestedModelStats.value = snapshot.models ?? []
      loadedModelSources.requested = true
    }
    chartsFailed.value = false
    trendUnavailable.value = snapshot.unavailable_sections?.includes('trend') ?? false
    groupsUnavailable.value = snapshot.unavailable_sections?.includes('groups') ?? false
    recordSnapshot(snapshot.usage_coverage, groupsUnavailable.value || trendUnavailable.value)
    trendData.value = snapshot.trend || []
    groupStats.value = snapshot.groups || []
  } catch (error) {
    if (seq !== chartReqSeq) return
    const unavailable = reportIncomplete('charts', error)
    chartsFailed.value = !unavailable
    trendUnavailable.value = unavailable
    groupsUnavailable.value = unavailable
    if (!unavailable) console.error('Failed to load chart data:', error)
  } finally {
    if (seq === chartReqSeq) chartsLoading.value = false
  }
}
const applyFilters = () => {
  pagination.page = 1
  requestedModelStats.value = []
  upstreamModelStats.value = []
  mappingModelStats.value = []
  inboundEndpointStats.value = []
  upstreamEndpointStats.value = []
  endpointPathStats.value = []
  invalidateModelStatsCache()
  loadLogs()
  loadStats()
  loadModelStats(modelDistributionSource.value, true)
  loadChartData()
  errPage.value = 1
  refreshErrors()
}
const refreshErrors = () => {
  if (activeTab.value === 'errors') {
    loadAdminErrors()
  } else {
    ++errReqSeq
    errLoading.value = false
    errRows.value = []
    errTotal.value = 0
  }
}
const refreshData = () => {
  if (rollingHours.value) updateRollingWindow(rollingHours.value)
  invalidateModelStatsCache()
  loadLogs()
  loadStats(true)
  loadModelStats(modelDistributionSource.value, true)
  loadChartData()
  refreshErrors()
  if (rankingMounted.value && !rollingHours.value) rankingRef.value?.reload()
}
const resetFilters = () => {
  appliedPreset.value = null
  rollingHours.value = undefined
  const range = getLast24HoursRangeDates()
  startDate.value = range.start
  endDate.value = range.end
  filters.value = { start_date: startDate.value, end_date: endDate.value, request_type: undefined, native_compaction_v2: null, billing_type: null, billing_mode: undefined }
  granularity.value = getGranularityForRange(startDate.value, endDate.value)
  applyFilters()
}
const handlePageChange = (p: number) => { pagination.page = p; loadLogs() }
const handlePageSizeChange = (s: number) => { pagination.page_size = s; pagination.page = 1; loadLogs() }
const handleSort = (key: string, order: 'asc' | 'desc') => {
  sortState.sort_by = key
  sortState.sort_order = order
  pagination.page = 1
  loadLogs()
}

const handleIpGeoBatchFailed = () => {
  appStore.showError(t('usage.ipGeo.batchFailed'))
}
const cancelExport = () => exportAbortController?.abort()
const openCleanupDialog = () => { cleanupDialogVisible.value = true }
const getRequestTypeLabel = (log: AdminUsageLog): string => {
  const requestType = resolveUsageRequestType(log)
  if (requestType === 'cyber') return t('usage.cyber')
  if (requestType === 'live') return t('usage.live')
  if (requestType === 'ws_v2') return t('usage.ws')
  if (requestType === 'stream') return t('usage.stream')
  if (requestType === 'sync') return t('usage.sync')
  return t('usage.unknown')
}

const exportToExcel = async () => {
  if (exportDisabled.value) return
  exporting.value = true
  exportProgress.show = true
  const seq = statsReqSeq.value
  const exportParams = { ...buildUsageListParams(1, 100, true), require_complete: true }
  const c = new AbortController(); exportAbortController = c
  try {
    let p = 1; let total = pagination.total; let exportedCount = 0
    const XLSX = await import('xlsx')
    const headers = [
      t('usage.time'), t('admin.usage.user'), t('admin.usage.username'), t('usage.apiKeyFilter'),
      t('admin.usage.account'), t('usage.requestedModel'), t('usage.sentUpstreamModel'), t('usage.upstreamResponseModel'), t('usage.upstreamModelMismatch'), t('usage.requestedReasoningEffort'), t('usage.reasoningEffort'), t('admin.usage.group'),
      t('usage.inboundEndpoint'), t('usage.upstreamEndpoint'),
      t('usage.type'),
      t('admin.usage.inputTokens'), t('admin.usage.outputTokens'),
      t('admin.usage.cacheReadTokens'), t('admin.usage.cacheCreationTokens'), t('usage.cacheHitRate'), t('usage.probe'),
      customerCreditHeader(t('admin.usage.inputCost')), customerCreditHeader(t('admin.usage.outputCost')),
      customerCreditHeader(t('usage.imageInputCost')), customerCreditHeader(t('usage.imageOutputCost')),
      customerCreditHeader(t('admin.usage.cacheReadCost')), customerCreditHeader(t('admin.usage.cacheCreationCost')),
      t('usage.rate'), t('usage.accountMultiplier'), customerCreditHeader(t('usage.original')), customerCreditHeader(t('usage.userBilled')), t('usage.accountBilled') + ' (' + t('usage.currencyUnknown') + ')',
      t('usage.requestedGroup'), t('usage.servedGroup'), t('usage.failover'), t('usage.attemptCount'),
      t('usage.priceVersion'), t('usage.lockedMultiplier'), customerCreditHeader(t('usage.lockedTotalCredit')),
      t('usage.firstToken'), t('usage.duration'), t('usage.deliveryRate'), t('usage.outputTps'),
      t('admin.usage.requestId'), t('admin.usage.upstreamRequestId'), t('usage.userAgent'), t('admin.usage.ipAddress')
    ]
    const ws = XLSX.utils.aoa_to_sheet([headers])
    while (true) {
      const res = await adminUsageAPI.list(
        { ...exportParams, page: p },
        { signal: c.signal }
      )
      if (c.signal.aborted) break; if (p === 1) { total = res.total; exportProgress.total = total }
      const rows = (res.items || []).map((log: AdminUsageLog) => [
        log.created_at, log.user?.email || '', log.user?.username?.trim() || '', log.api_key?.name || '', log.account?.name || '', log.model,
        log.upstream_model || log.model, log.upstream_response_model || '', log.upstream_model_mismatch == null ? '' : t(log.upstream_model_mismatch ? 'common.yes' : 'common.no'), formatReasoningEffort(log.reasoning_effort), formatReasoningEffort(log.upstream_reasoning_effort || log.reasoning_effort), log.group?.name || '',
        log.inbound_endpoint || '', log.upstream_endpoint || '', getRequestTypeLabel(log),
        log.input_tokens, log.output_tokens, log.cache_read_tokens, log.cache_creation_tokens, formatCacheHitRate(log), t(log.is_probe ? 'common.yes' : 'common.no'),
        log.input_cost ?? 0, log.output_cost ?? 0,
        log.image_input_cost ?? 0, log.image_output_cost ?? 0,
        log.cache_read_cost ?? 0, log.cache_creation_cost ?? 0,
        log.rate_multiplier?.toPrecision(4) || '1.00', (log.account_rate_multiplier ?? 1).toPrecision(4),
        log.total_cost?.toFixed(6) || '0.000000', log.actual_cost?.toFixed(6) || '0.000000',
        accountStatsExportValue(log),
        ...usageRoutingExport(log),
        storedCreditSnapshot(log)?.price_version ?? '', storedCreditSnapshot(log)?.group_multiplier ?? '', storedCreditSnapshot(log)?.total_credit ?? '',
        log.first_token_ms ?? '', log.duration_ms, formatDeliveryRate(log), formatUsageOutputRate(log),
        log.request_id || '', log.upstream_request_id || '', log.user_agent || '', log.ip_address || ''
      ])
      if (rows.length) {
        XLSX.utils.sheet_add_aoa(ws, rows, { origin: -1 })
      }
      exportedCount += rows.length
      exportProgress.current = exportedCount
      exportProgress.progress = total > 0 ? Math.min(100, Math.round(exportedCount / total * 100)) : 0
      if (exportedCount >= total || res.items.length < 100) break; p++
    }
    if(!c.signal.aborted) {
      const wb = XLSX.utils.book_new()
      XLSX.utils.book_append_sheet(wb, ws, 'Usage')
      saveAs(new Blob([XLSX.write(wb, { bookType: 'xlsx', type: 'array' })], { type: 'application/vnd.openxmlformats-officedocument.spreadsheetml.sheet' }), `usage_${usageExportRange(exportParams)}.xlsx`)
      appStore.showSuccess(t('usage.exportSuccess'))
    }
  } catch (error) {
    if (c.signal.aborted) return
    if (isUsageStatsIncomplete(error)) {
      if (seq === statsReqSeq.value) reportIncomplete('export', error)
      appStore.showError(t('usageCoverage.exportIncomplete'))
      return
    }
    console.error('Failed to export:', error)
    appStore.showError(t('usage.exportFailed'))
  }
  finally { if(exportAbortController === c) { exportAbortController = null; exporting.value = false; exportProgress.show = false } }
}

// Column visibility
const ALWAYS_VISIBLE = ['user', 'created_at']
const DEFAULT_HIDDEN_COLUMNS = ['reasoning_effort', 'request_id', 'upstream_request_id', 'user_agent']
const HIDDEN_COLUMNS_KEY = 'usage-hidden-columns'
const HIDDEN_COLUMNS_VERSION_KEY = 'usage-hidden-columns-version'
// 隐藏列版本链：每级只把当级新增列加入隐藏集，不重置用户已显式打开的列。
const HIDDEN_COLUMNS_PREV_VERSION = 'request-id-hidden-by-default'
const HIDDEN_COLUMNS_CURRENT_VERSION = 'upstream-request-id-hidden-by-default'

const allColumns = computed(() => [
  { key: 'user', label: t('admin.usage.user'), sortable: false },
  { key: 'username', label: t('admin.usage.username'), sortable: false },
  { key: 'api_key', label: t('usage.apiKeyFilter'), sortable: false },
  { key: 'account', label: t('admin.usage.account'), sortable: false },
  { key: 'model', label: t('usage.model'), sortable: true },
  { key: 'reasoning_effort', label: t('usage.reasoningEffort'), sortable: false },
  { key: 'endpoint', label: t('usage.endpoint'), sortable: false },
  { key: 'group', label: t('usage.recordedGroup'), sortable: false },
  { key: 'served_group', label: t('usage.servedGroup'), sortable: false },
  { key: 'stream', label: t('usage.type'), sortable: false },
  { key: 'billing_mode', label: t('admin.usage.billingMode'), sortable: false },
  { key: 'tokens', label: t('usage.tokens'), sortable: false },
  { key: 'cache_hit_rate', label: t('usage.cacheHitRate'), sortable: false },
  { key: 'cost', label: t('usage.cost'), sortable: false },
  { key: 'latency', label: t('usage.latency'), sortable: false },
  { key: 'created_at', label: t('usage.time'), sortable: true },
  { key: 'request_id', label: t('admin.usage.requestId'), sortable: false },
  { key: 'upstream_request_id', label: t('admin.usage.upstreamRequestId'), sortable: false },
  { key: 'user_agent', label: t('usage.userAgent'), sortable: false },
  { key: 'ip_address', label: t('admin.usage.ipAddress'), sortable: false }
])

const hiddenColumns = reactive<Set<string>>(new Set())

const toggleableColumns = computed(() =>
  allColumns.value.filter(col => !ALWAYS_VISIBLE.includes(col.key))
)

const visibleColumns = computed(() =>
  allColumns.value.filter(col =>
    ALWAYS_VISIBLE.includes(col.key) || !hiddenColumns.has(col.key)
  )
)

const isColumnVisible = (key: string) => !hiddenColumns.has(key)

const toggleColumn = (key: string) => {
  if (hiddenColumns.has(key)) {
    hiddenColumns.delete(key)
  } else {
    hiddenColumns.add(key)
  }
  try {
    localStorage.setItem(HIDDEN_COLUMNS_KEY, JSON.stringify([...hiddenColumns]))
    localStorage.setItem(HIDDEN_COLUMNS_VERSION_KEY, HIDDEN_COLUMNS_CURRENT_VERSION)
  } catch (e) {
    console.error('Failed to save columns:', e)
  }
}

// ---- 错误请求 tab 列设置(与用量明细同机制,独立存储) ----
const ERR_ALWAYS_VISIBLE = ['user', 'status', 'created_at', 'actions']
const ERR_DEFAULT_HIDDEN_COLUMNS = ['user_agent']
const ERR_HIDDEN_COLUMNS_KEY = 'usage-error-hidden-columns'

// key 集合须与 OpsErrorLogTable 内部 allColumns 一致
const errAllColumns = computed(() => [
  { key: 'user', label: t('admin.ops.errorLog.user') },
  { key: 'api_key', label: t('admin.ops.errorLog.apiKey') },
  { key: 'account', label: t('admin.ops.errorLog.account') },
  { key: 'platform', label: t('admin.ops.errorLog.platform') },
  { key: 'model', label: t('admin.ops.errorLog.model') },
  { key: 'endpoint', label: t('admin.ops.errorLog.endpoint') },
  { key: 'group', label: t('admin.ops.errorLog.group') },
  { key: 'type', label: t('admin.ops.errorLog.type') },
  { key: 'category', label: t('usage.errors.category') },
  { key: 'status', label: t('admin.ops.errorLog.status') },
  { key: 'message', label: t('admin.ops.errorLog.message') },
  { key: 'created_at', label: t('admin.ops.errorLog.time') },
  { key: 'user_agent', label: t('usage.userAgent') },
  { key: 'client_ip', label: t('admin.ops.errorLog.ip') },
  { key: 'actions', label: t('admin.ops.errorLog.action') },
])

const errHiddenColumns = reactive<Set<string>>(new Set())

const errToggleableColumns = computed(() =>
  errAllColumns.value.filter(col => !ERR_ALWAYS_VISIBLE.includes(col.key))
)

const errVisibleColumnKeys = computed(() =>
  errAllColumns.value
    .filter(col => ERR_ALWAYS_VISIBLE.includes(col.key) || !errHiddenColumns.has(col.key))
    .map(col => col.key)
)

const toggleErrColumn = (key: string) => {
  if (errHiddenColumns.has(key)) {
    errHiddenColumns.delete(key)
  } else {
    errHiddenColumns.add(key)
  }
  try {
    localStorage.setItem(ERR_HIDDEN_COLUMNS_KEY, JSON.stringify([...errHiddenColumns]))
  } catch (e) {
    console.error('Failed to save error columns:', e)
  }
}

const loadSavedErrColumns = () => {
  try {
    const saved = localStorage.getItem(ERR_HIDDEN_COLUMNS_KEY)
    const keys = saved ? (JSON.parse(saved) as string[]) : ERR_DEFAULT_HIDDEN_COLUMNS
    keys.forEach((key) => errHiddenColumns.add(key))
  } catch {
    ERR_DEFAULT_HIDDEN_COLUMNS.forEach((key) => errHiddenColumns.add(key))
  }
}

// 列设置下拉按当前 tab 分发
const currentToggleableColumns = computed(() =>
  activeTab.value === 'errors' ? errToggleableColumns.value : toggleableColumns.value
)
const isCurrentColumnVisible = (key: string) =>
  activeTab.value === 'errors' ? !errHiddenColumns.has(key) : isColumnVisible(key)
const toggleCurrentColumn = (key: string) =>
  activeTab.value === 'errors' ? toggleErrColumn(key) : toggleColumn(key)

const loadSavedColumns = () => {
  try {
    const saved = localStorage.getItem(HIDDEN_COLUMNS_KEY)
    if (saved) {
      (JSON.parse(saved) as string[]).forEach((key) => {
        hiddenColumns.add(key)
      })
      const savedVersion = localStorage.getItem(HIDDEN_COLUMNS_VERSION_KEY)
      if (savedVersion !== HIDDEN_COLUMNS_CURRENT_VERSION) {
        if (savedVersion !== HIDDEN_COLUMNS_PREV_VERSION) {
          hiddenColumns.add('request_id')
        }
        hiddenColumns.add('upstream_request_id')
        localStorage.setItem(HIDDEN_COLUMNS_KEY, JSON.stringify([...hiddenColumns]))
        localStorage.setItem(HIDDEN_COLUMNS_VERSION_KEY, HIDDEN_COLUMNS_CURRENT_VERSION)
      }
    } else {
      DEFAULT_HIDDEN_COLUMNS.forEach((key) => {
        hiddenColumns.add(key)
      })
      localStorage.setItem(HIDDEN_COLUMNS_VERSION_KEY, HIDDEN_COLUMNS_CURRENT_VERSION)
    }
  } catch {
    DEFAULT_HIDDEN_COLUMNS.forEach((key) => {
      hiddenColumns.add(key)
    })
  }
}

// Detail tabs
type DetailTab = 'usage' | 'errors' | 'ranking'
const activeTab = ref<DetailTab>('usage')
const detailTabs = computed(() => [
  { key: 'usage' as const, label: t('usage.tabs.usage'), icon: 'document' as const },
  { key: 'errors' as const, label: t('usage.tabs.errors'), icon: 'exclamationTriangle' as const },
  { key: 'ranking' as const, label: t('usage.tabs.ranking'), icon: 'chart' as const },
])
const usageFiltersRef = ref<InstanceType<typeof UsageFilters> | null>(null)
const rankingMounted = ref(false)
const rankingRef = ref<InstanceType<typeof UserTokenRanking> | null>(null)

const switchTab = (tab: DetailTab) => {
  activeTab.value = tab
  if (tab === 'errors' && errRows.value.length === 0) loadAdminErrors()
  if (tab === 'ranking') rankingMounted.value = true
}

// Error tab state
const errRows = ref<OpsErrorLog[]>([])
let errReqSeq = 0
const errLoading = ref(false)
const errPage = ref(1)
const errPageSize = ref(20)
const errTotal = ref(0)
const errSortBy = ref('created_at')
const errSortOrder = ref<'asc' | 'desc'>('desc')
const showErrorModal = ref(false)
const selectedErrorId = ref<number | null>(null)

// Ops uses [start, end). A calendar end date includes the entire local day, including DST changes.
const toRFC3339 = (date: string | undefined, nextDay = false): string | undefined => {
  if (!date) return undefined
  const local = new Date(date + 'T00:00:00')
  if (nextDay) local.setDate(local.getDate() + 1)
  return local.toISOString()
}

const loadAdminErrors = async () => {
  const seq = ++errReqSeq
  errLoading.value = true
  errRows.value = []
  errTotal.value = 0
  try {
    const resp = await listErrorLogs({
      page: errPage.value,
      page_size: errPageSize.value,
      view: 'all',
      start_time: filters.value.start_time ?? toRFC3339(filters.value.start_date),
      end_time: filters.value.end_time ?? toRFC3339(filters.value.end_date, true),
      user_id: filters.value.user_id ?? undefined,
      api_key_id: filters.value.api_key_id ?? undefined,
      account_id: filters.value.account_id ?? undefined,
      group_id: filters.value.group_id ?? undefined,
      model: filters.value.model || undefined,
      phase: filters.value.error_phase || undefined,
      category: filters.value.error_category || undefined,
      status_codes: filters.value.status_code != null ? String(filters.value.status_code) : undefined,
      sort_by: errSortBy.value,
      sort_order: errSortOrder.value,
    })
    if (seq !== errReqSeq) return
    errRows.value = resp.items
    errTotal.value = resp.total
  } catch (error) {
    if (seq !== errReqSeq) return
    console.error('Failed to load admin errors:', error)
    appStore.showError(t('usage.errors.failedToLoad'))
  } finally {
    if (seq === errReqSeq) errLoading.value = false
  }
}

const onErrSort = (sortBy: string, sortOrder: 'asc' | 'desc') => {
  errSortBy.value = sortBy
  errSortOrder.value = sortOrder
  errPage.value = 1
  loadAdminErrors()
}
const onErrPage = (p: number) => { errPage.value = p; loadAdminErrors() }
const onErrPageSize = (s: number) => { errPageSize.value = s; errPage.value = 1; loadAdminErrors() }
const openError = (id: number) => { selectedErrorId.value = id; showErrorModal.value = true }

const showColumnDropdown = ref(false)
const columnDropdownRef = ref<HTMLElement | null>(null)

const handleColumnClickOutside = (event: MouseEvent) => {
  if (columnDropdownRef.value && !columnDropdownRef.value.contains(event.target as HTMLElement)) {
    showColumnDropdown.value = false
  }
}

useRollingUsageRefresh(() => rollingHours.value, coverage, refreshData, billingReviewUntil)
onMounted(() => {
  applyRouteQueryFilters()
  void loadRouteUserFilterLabel()
  loadLogs()
  loadStats()
  loadModelStats(modelDistributionSource.value, true)
  window.setTimeout(() => {
    if (chartReqSeq === 0) void loadChartData()
  }, 120)
  loadSavedColumns()
  loadSavedErrColumns()
  document.addEventListener('click', handleColumnClickOutside)
})
onUnmounted(() => {
  ++chartReqSeq
  ++errReqSeq
  abortController?.abort()
  exportAbortController?.abort()
  document.removeEventListener('click', handleColumnClickOutside)
})

watch(modelDistributionSource, (source) => {
  void loadModelStats(source)
})

defineExpose({ requestedModelStats, refreshData })
</script>
