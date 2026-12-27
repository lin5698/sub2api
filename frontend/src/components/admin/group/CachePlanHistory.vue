<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { adminAPI } from '@/api/admin'
import type { ModelStat } from '@/types'

const fields = ['input', 'read', 'write', 'output'] as const
type Selection = {
  model: string
  usage: Record<typeof fields[number], number>
  source: 'history' | 'manual'
  requests: number
}

const props = defineProps<{ groupId: number; hours: number; model: string }>()
const emit = defineEmits<{ select: [selection: Selection] }>()
const { t, locale } = useI18n()
const numbers = computed(() => new Intl.NumberFormat(locale.value))
const manual = ref(false)
const revision = ref(0)
const status = ref<'loading' | 'failed' | 'invalid' | 'ready'>('loading')
const rows = ref<Selection[]>([])
const unverified = ref(false)

function historyRow(row: ModelStat): Selection {
  // Stored input already excludes both cache buckets. Never send account costs or other response fields to the simulator.
  const usage = { input: row.input_tokens, read: row.cache_read_tokens, write: row.cache_creation_tokens, output: row.output_tokens }
  if (!row.model.trim() || !Number.isSafeInteger(row.requests) || row.requests < 1 ||
    fields.some(key => !Number.isSafeInteger(usage[key]) || usage[key] < 0)) {
    throw new Error('Invalid model usage summary')
  }
  return { model: row.model, source: 'history', requests: row.requests, usage }
}

watch([() => props.groupId, () => props.hours, revision], async ([groupId, hours], _, onCleanup) => {
  let stale = false
  onCleanup(() => { stale = true })
  rows.value = []
  unverified.value = false
  // A nonpositive ID would remove the group filter on the server.
  if (!Number.isSafeInteger(groupId) || groupId <= 0 || ![1, 24, 168].includes(hours)) {
    status.value = 'invalid'
    return
  }
  status.value = 'loading'
  const end = Date.now()
  try {
    const response = await adminAPI.dashboard.getModelStats({
      group_id: groupId, model_source: 'requested', billing_mode: 'token',
      start_time: new Date(end - hours * 3_600_000).toISOString(), end_time: new Date(end).toISOString()
    })
    if (stale) return
    rows.value = response.models.map(historyRow).filter(row => fields.some(key => row.usage[key] > 0))
    unverified.value = Boolean(response.usage_coverage?.excluded.length)
    status.value = 'ready'
  } catch {
    if (!stale) status.value = 'failed'
  }
}, { immediate: true })

function emptyDraft() {
  return { model: props.model, requests: '1', input: '', read: '', write: '', output: '' }
}
const draft = ref(emptyDraft())
watch(() => props.groupId, () => {
  draft.value = emptyDraft()
  manual.value = false
})
watch(() => props.model, model => { draft.value.model = model })

function invalidCount(value: string) {
  return !/^[0-9]*$/.test(value) || !Number.isSafeInteger(Number(value))
}
const invalidRequests = computed(() => invalidCount(draft.value.requests) || Number(draft.value.requests) < 1)
const invalidCounts = computed(() => invalidRequests.value || fields.some(key => invalidCount(draft.value[key])))
const canApply = computed(() => !invalidCounts.value && Boolean(draft.value.model.trim()) &&
  fields.some(key => Number(draft.value[key]) > 0))

function applyManual() {
  if (!canApply.value) return
  const { model, requests, input, read, write, output } = draft.value
  emit('select', {
    model: model.trim(), source: 'manual', requests: Number(requests),
    usage: { input: Number(input), read: Number(read), write: Number(write), output: Number(output) }
  })
}
</script>

<template>
  <section class="min-w-0 space-y-3" :aria-label="t('cachePlanHistory.title')">
    <div class="flex flex-wrap items-center gap-2">
      <button type="button" class="btn btn-sm" :class="manual ? 'btn-secondary' : 'btn-primary'"
        :aria-pressed="!manual" @click="manual = false">
        {{ t('cachePlanHistory.history') }}
      </button>
      <button type="button" class="btn btn-sm" :class="manual ? 'btn-primary' : 'btn-secondary'"
        data-testid="history-manual" :aria-pressed="manual" @click="manual = true">
        {{ t('cachePlanHistory.manual') }}
      </button>
      <button v-if="!manual" type="button" class="btn btn-ghost btn-sm ml-auto" data-testid="history-refresh"
        :disabled="status === 'loading' || status === 'invalid'" @click="revision++">
        {{ t('cachePlanHistory.refresh') }}
      </button>
    </div>

    <template v-if="!manual">
      <p class="text-xs leading-relaxed text-ink-soft">
        {{ t('cachePlanHistory.scope', { hours }) }} {{ t('cachePlanHistory.caveat') }}
      </p>
      <p v-if="unverified" role="status" class="text-xs text-warning-700 dark:text-warning-300">
        {{ t('cachePlanHistory.unverified') }}
      </p>
      <p v-if="status === 'failed' || status === 'invalid'" role="alert" class="text-sm text-danger-600 dark:text-danger-400">
        {{ t(status === 'failed' ? 'cachePlanHistory.failed' : 'cachePlanHistory.invalid') }}
      </p>
      <p v-else-if="status === 'loading' || !rows.length" role="status" class="py-3 text-center text-sm text-ink-faint">
        {{ t(status === 'loading' ? 'cachePlanHistory.loading' : 'cachePlanHistory.empty') }}
      </p>
      <ul v-else class="max-h-64 divide-y divide-gray-200 overflow-y-auto rounded-lg border border-gray-200 dark:divide-dark-600 dark:border-dark-600">
        <li v-for="row in rows" :key="row.model">
          <button type="button" data-testid="history-row" class="w-full space-y-2 px-3 py-2.5 text-left hover:bg-gray-50 focus-visible:outline focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-primary-500 dark:hover:bg-dark-700"
            @click="emit('select', row)">
            <span class="flex flex-wrap items-baseline gap-x-3 gap-y-1">
              <span class="break-all text-sm font-medium text-ink">{{ row.model }}</span>
              <span class="text-xs text-ink-faint">{{ t('cachePlanHistory.requestCount', { count: numbers.format(row.requests) }, row.requests) }}</span>
              <span class="ml-auto text-xs font-medium text-primary-700 dark:text-primary-300">{{ t('cachePlanHistory.apply') }}</span>
            </span>
            <span class="grid grid-cols-2 gap-x-3 gap-y-1 text-xs sm:grid-cols-4">
              <span v-for="key in fields" :key="key" class="flex flex-wrap items-baseline gap-x-1.5">
                <span class="text-ink-faint">{{ t('cachePlanHistory.' + key) }}</span>
                <span class="break-all tabular-nums text-ink">{{ numbers.format(row.usage[key]) }}</span>
              </span>
            </span>
          </button>
        </li>
      </ul>
    </template>

    <div v-else class="space-y-3" @keydown.enter.prevent="applyManual">
      <div class="grid grid-cols-2 gap-3 sm:grid-cols-4">
        <label class="col-span-2 min-w-0 sm:col-span-3">
          <span class="input-label">{{ t('cachePlanHistory.model') }}</span>
          <input v-model="draft.model" name="model" type="text" autocomplete="off" class="input w-full" />
        </label>
        <label class="min-w-0 max-sm:col-span-2">
          <span class="input-label">{{ t('cachePlanHistory.requests') }}</span>
          <input v-model="draft.requests" name="requests" type="text" inputmode="numeric" autocomplete="off"
            :aria-invalid="invalidRequests" class="input w-full tabular-nums" />
        </label>
        <label v-for="key in fields" :key="key" class="min-w-0">
          <span class="input-label">{{ t('cachePlanHistory.' + key) }}</span>
          <input v-model="draft[key]" :name="key" type="text" inputmode="numeric" autocomplete="off" placeholder="0"
            :aria-invalid="invalidCount(draft[key])" class="input w-full tabular-nums" />
        </label>
      </div>
      <div class="flex flex-wrap items-center justify-between gap-2">
        <p v-if="invalidCounts" role="alert" class="min-w-0 flex-1 basis-48 text-xs text-danger-600 dark:text-danger-400">
          {{ t('cachePlanHistory.invalidCounts') }}
        </p>
        <p v-else class="min-w-0 flex-1 basis-48 text-xs leading-relaxed text-ink-soft">{{ t('cachePlanHistory.manualHint') }}</p>
        <button type="button" class="btn btn-primary btn-sm ml-auto" data-testid="manual-apply" :disabled="!canApply" @click="applyManual">
          {{ t('cachePlanHistory.apply') }}
        </button>
      </div>
    </div>
  </section>
</template>
