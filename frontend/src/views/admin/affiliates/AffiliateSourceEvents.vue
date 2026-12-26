<template>
  <section class="card overflow-hidden text-sm" aria-labelledby="source-events-title">
    <header class="flex flex-wrap items-start gap-3 border-b border-rule p-4">
      <div class="min-w-0 flex-1 basis-64 space-y-1">
        <h3 id="source-events-title" class="font-semibold text-ink">{{ t('affiliateGuard.sources.title') }}</h3>
        <p class="max-w-3xl text-ink-soft">{{ t('affiliateGuard.sources.description') }}</p>
      </div>
      <button type="button" class="btn btn-secondary btn-sm" :disabled="loading" @click="load(page)">
        {{ t('common.refresh') }}
      </button>
    </header>
    <p v-if="loading" role="status" class="p-8 text-center text-ink-soft">{{ t('common.loading') }}</p>
    <div v-else-if="error" role="alert" class="flex flex-wrap items-center justify-between gap-3 p-5">
      <span>{{ error }}</span>
      <button type="button" class="btn btn-secondary btn-sm" @click="load(page)">{{ t('common.retry') }}</button>
    </div>
    <p v-else-if="!events.length" class="p-8 text-center text-ink-soft">{{ t('affiliateGuard.sources.empty') }}</p>
    <article v-for="event in events" :key="event.id" class="space-y-2 border-b border-rule p-4 last:border-b-0">
      <div class="flex flex-wrap items-center gap-x-4 gap-y-1 text-ink">
        <strong>{{ t('affiliateGuard.sources.event', { id: event.id }) }}</strong>
        <span class="rounded bg-paper-inset px-2 py-1 text-xs font-medium">
          {{ t(event.source_kind === 'unknown' ? 'affiliateGuard.sources.unknown' : 'affiliateGuard.source.' + event.source_kind) }}
          <template v-if="event.source_id">#{{ event.source_id }}</template>
        </span>
        <span v-if="event.user_id">{{ t('affiliateGuard.sources.user', { id: event.user_id }) }}</span>
      </div>
      <p class="text-ink">{{ t('affiliateGuard.sources.reason.' + event.reason) }}</p>
      <div class="flex flex-wrap gap-x-5 gap-y-1 text-xs text-ink-soft">
        <span v-if="event.occurred_at">{{ t('affiliateGuard.sources.occurred', { date: formatDateTimeToMinute(event.occurred_at) }) }}</span>
        <span>{{ t('affiliateGuard.sources.recorded', { date: formatDateTimeToMinute(event.created_at) }) }}</span>
      </div>
    </article>
    <Pagination v-if="total > 0" :total="total" :page="page" :page-size="pageSize" :show-page-size-selector="false" @update:page="load" />
  </section>
</template>

<script setup lang="ts">
import { onMounted, onUnmounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { guardAPI, type AffiliateSourceEvent } from '@/api/admin/guard'
import Pagination from '@/components/common/Pagination.vue'
import { extractApiErrorMessage } from '@/utils/apiError'
import { formatDateTimeToMinute } from '@/utils/format'

const { t } = useI18n()
const events = ref<AffiliateSourceEvent[]>([])
const loading = ref(true)
const error = ref('')
const page = ref(1)
const total = ref(0)
const pageSize = 20
let latestRequest = 0

async function load(next: number): Promise<void> {
  const request = ++latestRequest
  loading.value = true
  error.value = ''
  events.value = []
  total.value = 0
  page.value = next
  try {
    const result = await guardAPI.listAffiliateSources(next, pageSize)
    if (request !== latestRequest) return
    // Reconciliation can remove the last page between refreshes.
    const lastPage = Math.max(1, Math.ceil(result.total / pageSize))
    if (next > lastPage) return load(lastPage)
    events.value = result.items
    total.value = result.total
  } catch (err) {
    if (request === latestRequest) error.value = extractApiErrorMessage(err, t('affiliateGuard.loadFailed'))
  } finally {
    if (request === latestRequest) loading.value = false
  }
}

onMounted(() => load(1))
onUnmounted(() => { latestRequest++ })
</script>
