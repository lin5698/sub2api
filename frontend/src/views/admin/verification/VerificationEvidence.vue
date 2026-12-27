<template>
  <div class="tabs" role="tablist" :aria-label="t('verificationRecords.details')" @keydown="onTabKey">
    <button v-for="tab in tabs" :id="uid + '-tab-' + tab" :key="tab" type="button" class="tab"
      :class="{ 'tab-active': active === tab }" role="tab" :aria-selected="active === tab" :tabindex="active === tab ? 0 : -1"
      :aria-controls="uid + '-panel-' + tab" @click="active = tab">
      {{ label('tabs', tab) }}
    </button>
  </div>
  <section v-for="tab in tabs" :id="uid + '-panel-' + tab" :key="tab" role="tabpanel" tabindex="0"
    :hidden="active !== tab" :aria-labelledby="uid + '-tab-' + tab" class="mt-4 rounded border border-rule">
    <template v-if="active === tab">
      <header class="border-b border-rule p-4">
        <h4 class="font-semibold text-ink">{{ label('tabs', tab) }}</h4>
        <p v-if="tab !== 'motion'" class="mt-1 text-sm text-ink-soft">
          {{ t('verificationRecords.' + tab + (tab === 'risk' ? '.scope' : '.hint')) }}
        </p>
      </header>
      <VerificationReplay v-if="tab === 'replay'" :points="record.trace" />
      <dl v-else-if="tab === 'risk'" class="fields grid-cols-2">
        <div><dt>{{ t('verificationRecords.risk.reason') }}</dt><dd>{{ label('reason', record.reason) }}</dd></div>
        <div><dt>{{ t('verificationRecords.modeLabel') }}</dt><dd>{{ label('mode', record.mode) }}</dd></div>
        <div v-if="record.reviewed_by"><dt>{{ t('verificationRecords.risk.reviewer') }}</dt><dd>#{{ record.reviewed_by }}</dd></div>
        <div v-if="record.review_note" class="col-span-full"><dt>{{ t('verificationRecords.risk.note') }}</dt><dd class="whitespace-pre-wrap">{{ record.review_note }}</dd></div>
      </dl>
      <template v-else-if="tab === 'motion'">
        <dl v-if="record.input || record.elapsed_ms || record.moves || record.trace?.length" class="fields grid-cols-2 sm:grid-cols-4">
          <div><dt>{{ t('verificationRecords.motion.input') }}</dt><dd>{{ label('input', record.input) }}</dd></div>
          <div><dt>{{ t('verificationRecords.motion.elapsed') }}</dt><dd>{{ record.elapsed_ms }} ms</dd></div>
          <div><dt>{{ t('verificationRecords.motion.moves') }}</dt><dd>{{ record.moves }}</dd></div>
          <div><dt>{{ t('verificationRecords.motion.samples') }}</dt><dd>{{ record.trace?.length ?? 0 }}</dd></div>
        </dl>
        <p v-else class="p-8 text-center text-ink-soft">{{ t('verificationRecords.motion.empty') }}</p>
      </template>
      <template v-else>
        <div class="border-b border-rule p-4">
          <h5 class="mb-3 font-semibold">{{ t('verificationRecords.environment.title') }}</h5>
          <dl class="grid gap-x-10 gap-y-3 sm:grid-cols-2">
            <div v-for="key in checks" :key="key" class="flex flex-wrap items-center justify-between gap-2">
              <dt>{{ label('environment', key) }}</dt>
              <dd v-if="record.checks?.[key] === undefined" class="text-ink-soft">{{ t('verificationRecords.environment.unchecked') }}</dd>
              <dd v-else class="inline-flex items-center gap-1" :class="record.checks[key] ? 'text-success-700 dark:text-success-400' : 'text-warning-700 dark:text-warning-400'">
                <Icon :name="record.checks[key] ? 'checkCircle' : 'exclamationCircle'" size="sm" aria-hidden="true" />
                {{ t(record.checks[key] ? 'verificationRecords.environment.match' : 'verificationRecords.environment.mismatch') }}
              </dd>
            </div>
          </dl>
        </div>
        <dl class="fields grid-cols-2 sm:grid-cols-4">
          <div><dt>{{ t('verificationRecords.environment.platform') }}</dt><dd>{{ label('platform', record.environment?.platform) }}</dd></div>
          <div><dt>{{ t('verificationRecords.environment.language') }}</dt><dd>{{ record.environment?.language || t('common.unknown') }}</dd></div>
          <div><dt>{{ t('verificationRecords.environment.timezone') }}</dt><dd>{{ offset }}</dd></div>
          <div><dt>{{ t('verificationRecords.environment.touch') }}</dt><dd>{{ record.environment?.max_touch_points ?? t('common.unknown') }}</dd></div>
        </dl>
      </template>
    </template>
  </section>
</template>

<script setup lang="ts">
import { computed, ref, useId } from 'vue'
import type { VerificationRecord } from '@/api/admin/localCaptcha'
import Icon from '@/components/icons/Icon.vue'
import VerificationReplay from './VerificationReplay.vue'
import { useVerificationLabels } from './useVerificationLabels'

const props = defineProps<{ record: VerificationRecord }>()
const { t, label } = useVerificationLabels()
const uid = useId()
const tabs = ['replay', 'risk', 'motion', 'environment'] as const
const active = ref<typeof tabs[number]>(props.record.trace?.length ? 'replay' : 'risk')
const checks = ['platform', 'language', 'timezone', 'touch'] as const
const offset = computed(() => {
  const minutes = props.record.environment?.timezone_offset
  if (minutes == null) return t('common.unknown')
  // Date.getTimezoneOffset() is positive west of UTC.
  const hours = Math.floor(Math.abs(minutes) / 60)
  return 'UTC' + (minutes > 0 ? '-' : '+') + String(hours).padStart(2, '0') + ':' + String(Math.abs(minutes % 60)).padStart(2, '0')
})

function onTabKey(event: KeyboardEvent) {
  const current = tabs.indexOf(active.value)
  let next: number
  switch (event.key) {
    case 'ArrowLeft': next = (current + tabs.length - 1) % tabs.length; break
    case 'ArrowRight': next = (current + 1) % tabs.length; break
    case 'Home': next = 0; break
    case 'End': next = tabs.length - 1; break
    default: return
  }
  event.preventDefault()
  active.value = tabs[next]
  document.getElementById(uid + '-tab-' + active.value)?.focus()
}
</script>

<style scoped>
.fields { @apply grid gap-px bg-rule; }
.fields > div { @apply min-w-0 bg-surface p-4; }
.fields dt { @apply mb-1 text-xs text-ink-soft; }
.fields dd { @apply break-words font-medium tabular-nums text-ink; }
@media (max-width: 639px) {
  .tabs { @apply grid grid-cols-2; }
  .tab { @apply whitespace-normal px-1; }
}
</style>
