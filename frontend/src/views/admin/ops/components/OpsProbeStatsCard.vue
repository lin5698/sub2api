<script setup lang="ts">
import { computed, ref, shallowRef, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { opsAPI, type OpsProbeStatsItem } from '@/api/admin/ops'
import Pagination from '@/components/common/Pagination.vue'
import { extractApiErrorMessage } from '@/utils/apiError'

const props = defineProps<{ groupIdFilter: number | null; refreshToken: number }>()
const { t } = useI18n()
const hours = ref(24)
const protocol = ref('')
const items = shallowRef<OpsProbeStatsItem[]>([])
const loading = ref(false)
const error = ref('')
const page = ref(1)
const pageSize = 20
const protocols = computed(() => [...new Set(items.value.map(row => row.protocol))].sort())
const rows = computed(() => protocol.value ? items.value.filter(row => row.protocol === protocol.value) : items.value)
const pageRows = computed(() => rows.value.slice((page.value - 1) * pageSize, page.value * pageSize))
const totals = computed(() => {
  let blocked = 0
  let marked = 0
  for (const row of rows.value) {
    blocked += row.blocked
    marked += row.marked
  }
  return { detected: blocked + marked, blocked, marked }
})

watch([hours, protocol, () => props.groupIdFilter], () => { page.value = 1 })
watch(
  [hours, () => props.groupIdFilter, () => props.refreshToken],
  async ([range, groupId], [previousRange, previousGroupId], onCleanup) => {
    if (range !== previousRange || groupId !== previousGroupId) items.value = []
    const controller = new AbortController()
    onCleanup(() => controller.abort())
    const end = new Date()
    end.setUTCMinutes(0, 0, 0)
    end.setUTCHours(end.getUTCHours() + 1)
    const start = new Date(end.getTime() - range * 3600000)
    loading.value = true
    error.value = ''
    try {
      const data = await opsAPI.getProbeStats({
        start_time: start.toISOString(),
        end_time: end.toISOString(),
        group_id: groupId ?? undefined
      }, { signal: controller.signal })
      if (controller.signal.aborted) return
      items.value = data.items
      if (page.value > Math.ceil(rows.value.length / pageSize)) page.value = 1
    } catch (err) {
      if (controller.signal.aborted) return
      error.value = extractApiErrorMessage(err, t('admin.ops.probes.loadFailed'))
      items.value = []
    } finally {
      if (!controller.signal.aborted) loading.value = false
    }
  },
  { immediate: true }
)
</script>

<template>
  <section class="card min-w-0 space-y-4 p-4 md:p-5" :aria-busy="loading">
    <div class="flex flex-wrap items-center justify-between gap-3">
      <div>
        <h3 class="text-sm font-bold text-ink">{{ t('admin.ops.probes.title') }}</h3>
        <p class="input-hint">{{ t('admin.ops.probes.scope') }}</p>
      </div>
      <div class="flex flex-wrap gap-2">
        <select v-model="hours" name="hours" class="input w-auto" :aria-label="t('admin.ops.systemLogs.timeRange')">
          <option v-for="n in [1, 6, 24, 168]" :key="n" :value="n">
            {{ t(n === 168 ? 'admin.ops.timeRange.7d' : `admin.ops.timeRange.${n}h`) }}
          </option>
        </select>
        <select v-model="protocol" name="protocol" class="input w-auto" :aria-label="t('admin.ops.probes.protocol')">
          <option value="">{{ t('admin.ops.probes.allProtocols') }}</option>
          <option v-if="protocol && !protocols.includes(protocol)" :value="protocol">{{ protocol }}</option>
          <option v-for="name in protocols" :key="name" :value="name">{{ name }}</option>
        </select>
      </div>
    </div>
    <p v-if="error" role="alert" class="text-sm text-danger-600 dark:text-danger-400">{{ error }}</p>
    <p v-else-if="loading && !items.length" class="text-sm text-ink-faint">{{ t('admin.ops.loadingText') }}</p>
    <p v-else-if="!rows.length" class="text-sm text-ink-faint">{{ t('admin.ops.probes.empty') }}</p>
    <template v-else>
      <dl class="grid grid-cols-3 gap-3">
        <div v-for="(count, key) in totals" :key="key">
          <dt class="text-xs text-ink-faint">{{ t(`admin.ops.probes.${key}`) }}</dt>
          <dd class="text-lg font-semibold tabular-nums text-ink">{{ count.toLocaleString() }}</dd>
        </div>
      </dl>
      <div class="max-h-[420px] overflow-auto rounded-xl border border-rule">
        <table class="min-w-full whitespace-nowrap text-left text-xs tabular-nums md:text-sm">
          <thead class="sticky top-0 bg-white text-ink-faint dark:bg-dark-800">
            <tr>
              <th v-for="key in ['hour', 'group', 'protocol', 'mode', 'rule']" :key="key" scope="col" class="p-2">
                {{ t(`admin.ops.probes.${key}`) }}
              </th>
              <th v-for="key in ['detected', 'blocked', 'marked']" :key="key" scope="col" class="p-2 text-right">
                {{ t(`admin.ops.probes.${key}`) }}
              </th>
            </tr>
          </thead>
          <tbody>
            <tr
              v-for="row in pageRows"
              :key="`${row.bucket}-${row.group_id}-${row.protocol}-${row.stream}-${row.rule}`"
              class="border-t border-rule text-ink"
            >
              <td class="p-2">{{ new Date(row.bucket).toISOString().slice(0, 16).replace('T', ' ') }}</td>
              <td class="p-2">#{{ row.group_id }}</td>
              <td class="p-2">{{ row.protocol }}</td>
              <td class="p-2">{{ t(row.stream ? 'admin.ops.probes.streaming' : 'admin.ops.probes.nonStreaming') }}</td>
              <td class="p-2 font-mono text-xs">{{ row.rule }}</td>
              <td class="p-2 text-right">{{ (row.blocked + row.marked).toLocaleString() }}</td>
              <td class="p-2 text-right">{{ row.blocked.toLocaleString() }}</td>
              <td class="p-2 text-right">{{ row.marked.toLocaleString() }}</td>
            </tr>
          </tbody>
        </table>
      </div>
      <Pagination
        v-if="rows.length > pageSize"
        v-model:page="page"
        :page-size="pageSize"
        :total="rows.length"
        :show-page-size-selector="false"
      />
    </template>
  </section>
</template>
