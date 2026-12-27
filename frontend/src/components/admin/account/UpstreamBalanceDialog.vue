<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import {
  saveBalance, testBalance,
  type BalanceItem, type BalanceReading, type BalanceSettings, type BalanceTemplate
} from '@/api/admin/upstreamBalance'
import BaseDialog from '@/components/common/BaseDialog.vue'
import PlatformIcon from '@/components/common/PlatformIcon.vue'
import Toggle from '@/components/common/Toggle.vue'
import Icon from '@/components/icons/Icon.vue'
import { formatDateTime, formatDateTimeToMinute } from '@/utils/format'
import { platformBadgeLightClass, platformLabel } from '@/utils/platformColors'
import {
  balanceErrorKey, balanceKindKey, balanceStateKey, formatBalanceAmount, formatBalanceReading, useBalanceRetryAt
} from './upstreamBalanceDisplay'

const props = defineProps<{ item: BalanceItem; busy: boolean }>()
const emit = defineEmits<{ close: []; saved: []; refresh: [id: number] }>()
const { t, locale } = useI18n()
const template = ref<BalanceTemplate>('')
const userID = ref('')
const token = ref('')
const threshold = ref<number | ''>(0)
const automatic = ref(false)
const interval = ref(15)
const intervals = [5, 15, 30, 60]
const testResult = ref<BalanceReading>()
const error = ref('')
const action = ref<'test' | 'save'>()
let request: AbortController | undefined

const editable = computed(() => props.item.templates.length > 0 || !!props.item.template)
const matchingSource = computed(() => template.value === props.item.template && (
  template.value !== 'newapi' || (Number(userID.value) === props.item.user_id && !token.value)
))
const retryAt = useBalanceRetryAt(() => matchingSource.value ? props.item : undefined)
const showRefresh = computed(() => props.item.template && props.item.templates.includes(props.item.template) &&
  matchingSource.value && props.item.error_code !== 'source_changed')
const percent = computed(() => (template.value === 'native' && props.item.account_type === 'oauth') ||
  (testResult.value ?? (matchingSource.value ? props.item.reading : undefined))?.unit === '%')
const thresholdMax = computed(() => percent.value ? 100 : 1e12)
const validThreshold = computed(() => {
  const n = threshold.value
  return typeof n === 'number' && n >= 0 && n <= thresholdMax.value && Number(n.toFixed(6)) === n
})
const validID = computed(() => /^[1-9]\d*$/.test(userID.value) && Number.isSafeInteger(Number(userID.value)))
const canKeepToken = computed(() => props.item.has_access_token && props.item.template === 'newapi' &&
  props.item.error_code !== 'source_changed' &&
  validID.value && Number(userID.value) === props.item.user_id)
const validToken = computed(() => token.value ? /^[!-~]{1,4096}$/.test(token.value) : canKeepToken.value)
const valid = computed(() => {
  if (!template.value) return !!props.item.template
  return props.item.templates.includes(template.value) && validThreshold.value &&
    (template.value !== 'newapi' || (validID.value && validToken.value))
})
const locked = computed(() => props.busy || !!action.value)
const status = computed(() => {
  switch (props.item.state) {
    case 'ok': return ['badge-success', 'checkCircle'] as const
    case 'low': return ['badge-warning', 'exclamationTriangle'] as const
    case 'empty':
    case 'failed': return ['badge-danger', 'exclamationCircle'] as const
    default: return ['badge-gray', 'infoCircle'] as const
  }
})
const label = computed(() => {
  const reading = props.item.reading
  if (!reading) return t('upstreamBalanceDialog.available')
  const kind = t(balanceKindKey(reading.kind))
  return props.item.state === 'failed' ? t('upstreamBalanceDialog.previous', { kind }) : kind
})
const templates = computed(() => ({
  sub2api: 'Sub2API', newapi: 'New API', native: t('upstreamBalanceDialog.native'),
  '': props.item.template ? t('upstreamBalanceDialog.off') : t('upstreamBalanceDialog.choose')
}))

function clearFeedback() {
  testResult.value = undefined
  error.value = ''
}
function discard() {
  request?.abort()
  request = undefined
  action.value = undefined
  token.value = ''
  clearFeedback()
}
function close() {
  if (action.value === 'save') return
  discard()
  emit('close')
}
// Snapshot-only refreshes must not overwrite edits. Never carry query credentials to another identity.
watch([
  () => props.item.account_id,
  () => props.item.source,
  () => props.item.target_revision,
  () => props.item.version,
  () => props.item.error_code === 'source_changed'
], () => {
  discard()
  const item = props.item
  template.value = item.template
  userID.value = item.user_id ? String(item.user_id) : ''
  threshold.value = item.threshold
  automatic.value = item.interval_minutes > 0
  interval.value = item.interval_minutes || 15
}, { immediate: true })
watch([template, userID], () => { token.value = '' }, { flush: 'sync' })
watch([template, userID, token, threshold, automatic, interval, () => props.busy], clearFeedback)
onBeforeUnmount(discard)

function settings(): BalanceSettings {
  const result: BalanceSettings = {
    template: template.value, version: props.item.version,
    threshold: template.value ? Number(threshold.value) : 0,
    interval_minutes: template.value && automatic.value ? interval.value : 0
  }
  if (template.value === 'newapi') {
    result.user_id = Number(userID.value)
    if (token.value) {
      result.access_token = token.value
      result.expected_source = props.item.source
      result.target_revision = props.item.target_revision
    }
  }
  return result
}
async function submit(mode: 'test' | 'save') {
  if (locked.value || !valid.value || (mode === 'test' && (!template.value || retryAt.value))) return
  clearFeedback()
  const controller = new AbortController()
  request = controller
  action.value = mode
  try {
    if (mode === 'test') {
      const result = await testBalance(props.item.account_id, settings(), controller.signal)
      if (!controller.signal.aborted) testResult.value = result
    } else {
      await saveBalance(props.item.account_id, settings(), controller.signal)
      if (controller.signal.aborted) return
      token.value = ''
      emit('saved')
    }
  } catch (e) {
    if (controller.signal.aborted) return
    // Raw upstream errors can contain credentials. Only render our own localized messages.
    error.value = (e as { status?: number } | null)?.status === 409
      ? 'upstreamBalanceDialog.changed'
      : mode === 'save' ? 'upstreamBalanceDialog.saveFailed' : 'upstreamBalanceDialog.testFailed'
  } finally {
    if (request === controller) {
      request = undefined
      action.value = undefined
    }
  }
}
</script>

<template>
  <BaseDialog show :title="t('upstreamBalanceDialog.title')" width="normal" close-on-click-outside @close="close">
    <form id="upstream-balance-settings" class="space-y-4 text-sm text-ink" @submit.prevent="submit('save')">
      <div class="flex items-center gap-3">
        <span class="brand" :class="platformBadgeLightClass(item.platform)">
          <PlatformIcon :platform="item.platform" size="lg" aria-hidden="true" />
        </span>
        <div class="min-w-0 break-words">
          <strong class="text-[15px] font-semibold">{{ item.name }}</strong>
          <div class="mt-0.5 text-xs text-ink-faint">{{ platformLabel(item.platform) }} · #{{ item.account_id }}</div>
        </div>
      </div>

      <section class="summary space-y-1.5 border border-rule p-3 sm:p-4" aria-live="polite">
        <div class="flex flex-wrap items-center gap-2 text-[13px] text-ink-soft">
          {{ label }}
          <span class="badge" :class="status[0]">
            <Icon :name="status[1]" size="xs" />{{ t(balanceStateKey(item.state)) }}
          </span>
        </div>
        <div class="flex flex-wrap items-center justify-between gap-2">
          <div class="amount text-[29px] font-semibold leading-tight tracking-tight tabular-nums sm:text-[34px]">
            {{ formatBalanceReading(item.reading, locale) }}
            <small v-if="item.reading?.limit != null && !item.reading.unlimited && item.reading.unit !== '%'"
              class="font-read text-sm font-medium tracking-normal text-ink-faint">
              / {{ formatBalanceAmount(item.reading.limit, locale) }}
            </small>
          </div>
          <button v-if="showRefresh" type="button" class="btn btn-secondary btn-sm" :disabled="locked || !!retryAt"
            data-testid="balance-refresh" @click="emit('refresh', item.account_id)">
            <Icon name="refresh" size="sm" :class="{ 'motion-safe:animate-spin': busy }" />
            {{ busy ? t('upstreamBalanceDialog.refreshing') : item.state === 'failed' ? t('upstreamBalanceDialog.retry') : t('upstreamBalanceDialog.refresh') }}
          </button>
        </div>
        <p v-if="item.state === 'failed'" class="text-[13px] text-danger-700 dark:text-danger-300">
          {{ t(balanceErrorKey(item.error_code)) }}
          <span v-if="retryAt"> · {{ t('upstreamBalanceDisplay.retryAt', { time: formatDateTime(retryAt, undefined, locale) }) }}</span>
        </p>
        <p v-else-if="!item.templates.length" class="text-[13px] text-ink-soft">{{ t('upstreamBalanceDialog.unavailable') }}</p>
        <p v-else-if="item.state === 'off'" class="text-[13px] text-ink-soft">{{ t('upstreamBalanceDialog.configure') }}</p>
        <p v-else-if="item.state === 'low'" class="text-[13px] text-warning-700 dark:text-warning-300">
          {{ t('upstreamBalanceDialog.below', { amount: formatBalanceAmount(item.threshold, locale) + (item.reading?.unit === '%' ? '%' : '') }) }}
        </p>
        <p v-if="item.reading?.window || item.reading?.reset_at" class="flex flex-wrap gap-2 text-[13px] text-ink-soft">
          <span v-if="item.reading.window">{{ item.reading.window }}</span>
          <span v-if="item.reading.reset_at">{{ t('upstreamBalanceDialog.reset', { time: formatDateTimeToMinute(item.reading.reset_at, locale) }) }}</span>
        </p>
        <div class="meta flex flex-wrap justify-between gap-2 border-t border-rule pt-3 text-xs text-ink-faint">
          <span><Icon name="globe" size="sm" />{{ t('upstreamBalanceDialog.source') }} <bdi>{{ item.source || '—' }}</bdi></span>
          <span><Icon name="clock" size="sm" />{{ t('upstreamBalanceDialog.lastSuccess') }} {{ formatDateTimeToMinute(item.success_at, locale) || '—' }}</span>
        </div>
      </section>
      <div v-if="item.shared > 1" class="flex items-center gap-1.5 text-xs text-ink-faint">
        <Icon name="link" size="sm" class="shrink-0" />{{ t('upstreamBalanceDialog.shared', { count: item.shared }) }}
      </div>

      <fieldset v-if="editable" :disabled="locked" class="min-w-0 space-y-3">
        <legend class="pt-1 text-[15px] font-semibold">{{ t('upstreamBalanceDialog.settings') }}</legend>
        <div class="fields grid gap-3" :class="{ split: template }">
          <label>
            <span class="input-label">{{ t('upstreamBalanceDialog.template') }}</span>
            <span class="control">
              <select v-model="template" class="input" data-testid="balance-template">
                <option value="">{{ templates[''] }}</option>
                <option v-if="item.template && !item.templates.includes(item.template)" :value="item.template" disabled>{{ templates[item.template] }}</option>
                <option v-for="name in item.templates" :key="name" :value="name">{{ templates[name] }}</option>
              </select>
              <Icon name="chevronDown" size="sm" />
            </span>
          </label>
          <label v-if="template">
            <span class="input-label">{{ t('upstreamBalanceDialog.threshold') }}{{ percent ? ' (%)' : '' }}</span>
            <input v-model.number="threshold" type="number" class="input tabular-nums" required min="0" :max="thresholdMax"
              step="0.000001" inputmode="decimal" data-testid="balance-threshold" :aria-invalid="!validThreshold" />
            <span v-if="!validThreshold" class="input-error-text block">
              {{ percent ? t('upstreamBalanceDialog.invalidPercent') : t('upstreamBalanceDialog.invalidThreshold') }}
            </span>
          </label>
        </div>
        <template v-if="template === 'newapi'">
          <label class="block">
            <span class="input-label">{{ t('upstreamBalanceDialog.userId') }}</span>
            <input v-model="userID" data-testid="balance-user-id" class="input tabular-nums" required inputmode="numeric"
              autocomplete="off" :aria-invalid="!!userID && !validID" />
            <span v-if="userID && !validID" class="input-error-text block">{{ t('upstreamBalanceDialog.invalidId') }}</span>
          </label>
          <label class="block">
            <span class="input-label">{{ t('upstreamBalanceDialog.token') }}</span>
            <input v-model="token" class="input" type="password" autocomplete="new-password" autocapitalize="none"
              spellcheck="false" :required="!canKeepToken" :aria-invalid="!!token && !validToken"
              :placeholder="canKeepToken ? t('upstreamBalanceDialog.keepToken') : t('upstreamBalanceDialog.enterToken')" />
            <span v-if="token && !validToken" class="input-error-text block">{{ t('upstreamBalanceDialog.invalidToken') }}</span>
            <span v-else class="input-hint block">{{ t('upstreamBalanceDialog.tokenHint') }}</span>
          </label>
        </template>
        <div v-if="template" class="flex flex-wrap items-center gap-2">
          <div class="grow">
            <strong class="font-semibold">{{ t('upstreamBalanceDialog.automatic') }}</strong>
            <p v-if="!automatic" class="mt-0.5 text-xs text-ink-faint">{{ t('upstreamBalanceDialog.manualOnly') }}</p>
          </div>
          <span v-if="automatic" class="control">
            <select v-model.number="interval" class="input" :aria-label="t('upstreamBalanceDialog.interval')" data-testid="balance-interval">
              <option v-for="minutes in intervals" :key="minutes" :value="minutes">{{ t('upstreamBalanceDialog.every', { minutes }) }}</option>
            </select>
            <Icon name="chevronDown" size="sm" />
          </span>
          <Toggle v-model="automatic" :aria-label="t('upstreamBalanceDialog.automatic')" />
        </div>
        <p v-if="!template && item.template" class="text-xs text-warning-700 dark:text-warning-300">{{ t('upstreamBalanceDialog.disableHint') }}</p>
        <p v-if="template" class="text-xs text-ink-faint">{{ t('upstreamBalanceDialog.note') }}</p>
      </fieldset>
    </form>
    <template #footer>
      <p v-if="error" class="w-full text-[13px] text-danger-700 dark:text-danger-300" role="alert">{{ t(error) }}</p>
      <p v-else-if="testResult" class="flex w-full items-center gap-1.5 text-[13px] text-success-700 dark:text-success-300" role="status">
        <Icon name="checkCircle" size="sm" class="shrink-0" />
        {{ t('upstreamBalanceDialog.tested', { kind: t(balanceKindKey(testResult.kind)), amount: formatBalanceReading(testResult, locale) }) }}
      </p>
      <div class="actions flex w-full flex-wrap items-center justify-end gap-2">
        <button v-if="editable" type="button" class="btn btn-secondary mr-auto" data-testid="balance-test"
          :disabled="locked || !valid || !template || !!retryAt" @click="submit('test')">
          <Icon name="beaker" size="sm" />{{ action === 'test' ? t('upstreamBalanceDialog.testing') : t('upstreamBalanceDialog.test') }}
        </button>
        <button type="button" class="btn btn-ghost" :disabled="action === 'save'" data-testid="balance-cancel" @click="close">
          {{ editable ? t('common.cancel') : t('common.close') }}
        </button>
        <button v-if="editable" type="submit" form="upstream-balance-settings" class="btn btn-primary" data-testid="balance-save" :disabled="locked || !valid">
          {{ action === 'save' ? t('upstreamBalanceDialog.saving') : t('upstreamBalanceDialog.save') }}
        </button>
      </div>
    </template>
  </BaseDialog>
</template>

<style scoped>
.brand { display: grid; place-items: center; flex-shrink: 0; width: 38px; height: 38px; border-radius: var(--radius-cut); }
.summary { border-radius: var(--radius-cut); background: rgb(var(--signal) / .035); }
.amount { font-family: var(--font-read); overflow-wrap: anywhere; }
.summary .meta { margin-top: 13px; }
.meta > span { display: flex; align-items: center; flex-wrap: wrap; gap: 5px; }
.meta bdi { color: rgb(var(--ink-soft)); overflow-wrap: anywhere; }
.fields.split { grid-template-columns: repeat(2, minmax(0, 1fr)); }
.control { display: block; position: relative; }
.control .input { padding-right: 32px; appearance: none; cursor: pointer; }
.control svg { position: absolute; right: 11px; top: 50%; transform: translateY(-50%); pointer-events: none; color: rgb(var(--ink-faint)); }
@media (max-width: 480px) {
  .actions { gap: 4px; }
  .actions .btn { padding-inline: 9px; white-space: nowrap; }
}
@media (max-width: 374px) {
  .fields.split { grid-template-columns: 1fr; }
  .actions .btn { padding-inline: 7px; }
  .actions .btn svg { display: none; }
}
</style>
