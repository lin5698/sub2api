<template>
  <AppLayout>
    <template #pageMeta>{{ t('verificationRecords.period') }}</template>
    <section class="card overflow-hidden text-sm" :aria-label="t('verificationRecords.title')">
      <div class="flex flex-wrap items-center gap-3 border-b border-rule p-4">
        <label class="flex min-w-0 items-center gap-2 text-ink-soft max-sm:w-full">
          <span class="shrink-0">{{ t('common.status') }}</span>
          <select v-model="status" class="input min-w-36" @change="load(1)">
            <option value="">{{ t('common.all') }}</option>
            <option v-for="value in verificationStatuses" :key="value" :value="value">{{ label('status', value) }}</option>
          </select>
        </label>
        <button type="button" class="btn" :class="status === 'pending' ? 'btn-primary' : 'btn-secondary'"
          :aria-pressed="status === 'pending'" @click="togglePending">
          <Icon name="clock" size="sm" aria-hidden="true" />{{ t('verificationRecords.queue') }}
        </button>
        <button ref="refreshButton" type="button" class="btn btn-secondary ml-auto" :disabled="loading" :title="t('common.refresh')" @click="load(page)">
          <Icon name="refresh" size="sm" aria-hidden="true" /><span class="sr-only sm:not-sr-only">{{ t('common.refresh') }}</span>
        </button>
      </div>
      <div v-if="loading" role="status" class="flex items-center justify-center gap-2 p-12 text-ink-soft">
        <span class="spinner" aria-hidden="true" />{{ t('common.loading') }}
      </div>
      <div v-else-if="failed" role="alert" class="flex flex-wrap items-center justify-center gap-3 p-8">
        <Icon name="exclamationCircle" aria-hidden="true" />{{ t('verificationRecords.loadFailed') }}
        <button type="button" class="btn btn-secondary" @click="load(page)">{{ t('common.retry') }}</button>
      </div>
      <div v-else-if="!items.length" role="status" class="flex flex-col items-center gap-3 p-12 text-center text-ink-soft">
        <Icon name="inbox" size="xl" aria-hidden="true" />
        {{ t(status === 'pending' ? 'verificationRecords.queueEmpty' : 'verificationRecords.empty') }}
      </div>
      <template v-else>
        <div class="hidden bg-paper-inset px-4 py-2 text-xs text-ink-soft lg:grid record-grid" aria-hidden="true">
          <span>{{ t('verificationRecords.record') }}</span>
          <span>{{ t('verificationRecords.operation') }}</span>
          <span>{{ t('verificationRecords.method') }}</span>
          <span>{{ t('common.status') }}</span>
          <span class="text-right">{{ t('common.actions') }}</span>
        </div>
        <ul class="divide-y divide-rule">
          <li v-for="item in items" :key="item.id" class="record-grid grid grid-cols-[1fr_auto] items-center gap-y-3 px-4 py-3 hover:bg-paper-inset">
            <div class="min-w-0">
              <time class="block font-medium tabular-nums text-ink" :datetime="item.created_at">{{ timestamp(item.created_at) }}</time>
              <div class="mt-1 break-all font-read text-xs text-ink-soft">
                <span v-if="item.kind === 'assist' && item.expires_at" class="mr-1 hidden lg:inline">{{ t('verificationRecords.review.code') }}</span>{{ item.id }}
              </div>
            </div>
            <div class="col-start-1 row-start-2 min-w-0 lg:col-auto lg:row-auto">
              <p class="font-medium text-ink">{{ label('action', item.action) }}</p>
              <bdi v-if="item.masked_target" class="mt-1 block break-all text-xs text-ink-soft">{{ item.masked_target }}</bdi>
            </div>
            <div class="col-span-2 text-ink lg:col-auto">
              {{ label('kind', item.kind) }}
              <p class="mt-1 text-xs text-ink-soft">
                {{ needsReview(item) ? t('verificationRecords.expires', { date: timestamp(item.expires_at) }) : label('mode', item.mode) }}
              </p>
            </div>
            <div class="col-start-2 row-start-1 text-right lg:col-auto lg:row-auto lg:text-left">
              <span class="badge" :class="statusBadge[item.status]">{{ label('status', item.status) }}</span>
            </div>
            <button type="button" class="btn col-start-2 row-start-2 justify-self-end lg:col-auto lg:row-auto"
              :class="needsReview(item) ? 'btn-primary' : 'btn-secondary'" aria-haspopup="dialog"
              :aria-label="t(needsReview(item) ? 'verificationRecords.reviewRecord' : 'verificationRecords.openRecord', { id: item.id })"
              @click="selected = item">
              {{ t(needsReview(item) ? 'verificationRecords.review.open' : 'verificationRecords.open') }}
            </button>
          </li>
        </ul>
        <Pagination :total="total" :page="page" :page-size="pageSize" :show-page-size-selector="false" @update:page="load" />
      </template>
    </section>
    <VerificationDetailsDialog :record="selected" @close="selected = null" @reviewed="refreshAfterDecision" />
  </AppLayout>
</template>

<script setup lang="ts">
import { nextTick, onMounted, onUnmounted, ref } from 'vue'
import { verificationRecordsAPI, verificationStatuses, type VerificationRecord, type VerificationStatus } from '@/api/admin/localCaptcha'
import Pagination from '@/components/common/Pagination.vue'
import Icon from '@/components/icons/Icon.vue'
import AppLayout from '@/components/layout/AppLayout.vue'
import VerificationDetailsDialog from './VerificationDetailsDialog.vue'
import { needsReview, statusBadge, useVerificationLabels } from './useVerificationLabels'

const { t, label, timestamp } = useVerificationLabels()
const items = ref<VerificationRecord[]>([])
const selected = ref<VerificationRecord | null>(null)
const status = ref<VerificationStatus | ''>('')
const pageSize = 20
const page = ref(1)
const total = ref(0)
const loading = ref(true)
const failed = ref(false)
const refreshButton = ref<HTMLButtonElement>()
let latestRequest = 0

function togglePending() {
  status.value = status.value === 'pending' ? '' : 'pending'
  void load(1)
}

async function load(next: number): Promise<void> {
  const request = ++latestRequest
  page.value = next
  loading.value = true
  failed.value = false
  try {
    const result = await verificationRecordsAPI.list({ page: next, page_size: pageSize, status: status.value })
    if (request !== latestRequest) return
    const last = Math.max(1, result.pages)
    if (next > last) return load(last)
    items.value = result.items
    total.value = result.total
  } catch {
    if (request === latestRequest) failed.value = true
  } finally {
    if (request === latestRequest) loading.value = false
  }
}

async function refreshAfterDecision() {
  selected.value = null
  await load(page.value)
  await nextTick()
  // The reviewed row can disappear from the pending queue.
  if (document.activeElement === document.body) refreshButton.value?.focus()
}

onMounted(() => load(1))
onUnmounted(() => { latestRequest++ })
</script>

<style scoped>
.record-grid { @apply gap-x-3; }
@screen lg {
  .record-grid { grid-template-columns: minmax(0, 1.5fr) minmax(0, 1.15fr) minmax(0, 1fr) minmax(7rem, 0.65fr) 5.5rem; }
}
</style>
