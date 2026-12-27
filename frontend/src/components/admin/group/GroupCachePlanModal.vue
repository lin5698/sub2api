<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { getCachePlan, saveCachePlan, type CachePlan } from '@/api/admin/cachePlan'
import type { CachePeriodLoader } from '@/api/groups'
import { additionalCacheTokens } from '@/utils/cachePlanPricing'
import type { AdminGroup } from '@/types'
import { useAppStore } from '@/stores/app'
import { platformLabel } from '@/utils/platformColors'
import BaseDialog from '@/components/common/BaseDialog.vue'
import Toggle from '@/components/common/Toggle.vue'
import PlatformIcon from '@/components/common/PlatformIcon.vue'
import Icon from '@/components/icons/Icon.vue'
import CachePlanCustomerPreview from '@/components/user/CachePlanCustomerPreview.vue'
import CachePlanCalculator from './CachePlanCalculator.vue'
import CachePlanHistory from './CachePlanHistory.vue'
import CachePlanSimulation from './CachePlanSimulation.vue'
import { exampleUsage, invalidPlan, isPlanPercent, modelRows, type CacheSample, type ModelTarget } from './cachePlanEditor'

const props = defineProps<{ show: boolean; group: AdminGroup | null }>()
const emit = defineEmits<{ close: [] }>()
const { t } = useI18n()
const app = useAppStore()
const scope = computed(() => props.group === null ? null : props.group.id)
const tabs = ['quote', 'reduction', 'models', 'history', 'simulation', 'preview'] as const
const tab = ref<typeof tabs[number]>('quote')
const modes = computed<CachePlan['mode'][]>(() => props.group ? ['inherit', 'custom', 'off'] : ['custom', 'off'])
const windows = [1, 24, 168] as const
const range = ref<CachePlan['window_hours']>(24)
const defaults = ref<CachePlan>()
const draft = ref<CachePlan>()
const rules = ref<ModelTarget[]>([])
const sample = ref(exampleUsage())
const initial = ref('')
let savedLossPct = 0
const loading = ref(false)
const saving = ref(false)
const saveError = ref(false)
const discarding = ref(false)
const inherited = computed(() => draft.value?.mode === 'inherit')
const enabled = computed(() => (inherited.value ? defaults.value : draft.value)?.mode === 'custom')
const displayedRules = computed(() => inherited.value && defaults.value ? modelRows(defaults.value) : rules.value)
const plan = computed<CachePlan | undefined>(() => {
  const local = draft.value
  if (!local || !defaults.value) return undefined
  const base = inherited.value ? defaults.value : local
  return {
    ...base, mode: local.mode,
    model_targets: Object.fromEntries(displayedRules.value.map(row => [row.name.trim(), row.pct])),
    dynamic_enabled: local.dynamic_enabled, show_to_users: local.show_to_users,
    window_hours: local.window_hours, loss_pct: local.loss_pct
  }
})
const validation = computed(() => plan.value ? invalidPlan(plan.value, displayedRules.value) : null)
const dirty = computed(() => !!plan.value && (!!validation.value || JSON.stringify(plan.value) !== initial.value))
const hint = computed(() => {
  if (!props.group) return 'globalHint'
  if (inherited.value) return enabled.value ? 'inheriting' : 'globalOff'
  return enabled.value ? 'local' : 'disabled'
})

// A response for a closed dialog or a different group must never touch the current draft.
let revision = 0
async function load() {
  const request = ++revision
  draft.value = undefined
  defaults.value = undefined
  saving.value = saveError.value = discarding.value = false
  tab.value = 'quote'
  sample.value = exampleUsage()
  range.value = 24
  if (!props.show) return
  loading.value = true
  try {
    const result = await getCachePlan(scope.value)
    if (revision !== request) return
    rules.value = modelRows(result.plan)
    savedLossPct = result.plan.loss_pct
    defaults.value = result.defaults
    draft.value = { ...result.plan }
    initial.value = JSON.stringify(plan.value)
  } catch {
    if (revision === request) draft.value = undefined
  } finally {
    if (revision === request) loading.value = false
  }
}
watch([() => props.show, scope], load, { immediate: true })
onBeforeUnmount(() => { revision++ })

function setDynamic(value: boolean) {
  if (!draft.value) return
  draft.value.dynamic_enabled = value
  // A hidden invalid input must not prevent the administrator from opting out.
  if (!value && !isPlanPercent(draft.value.loss_pct)) draft.value.loss_pct = savedLossPct
}
function changeMode(mode: CachePlan['mode']) {
  if (!draft.value || mode === draft.value.mode) return
  draft.value.mode = mode
  if (!enabled.value) {
    setDynamic(false)
    draft.value.show_to_users = false
  }
}
function changeParameters(values: Partial<CachePlan>) {
  if (draft.value && !inherited.value) Object.assign(draft.value, values)
}
function applyReduction(target: number) {
  if (!draft.value || inherited.value || validation.value || !isPlanPercent(target)) return
  const model = sample.value.model.trim().toLowerCase()
  const override = rules.value.find(row => row.name.trim().toLowerCase() === model)
  if (override) override.pct = target
  else draft.value.target_pct = target
  tab.value = 'quote'
}
function selectSample(selected: CacheSample) {
  sample.value = selected
  tab.value = 'quote'
}
function tryModel(name: string) {
  const current = sample.value
  selectSample({ ...current, model: name.trim(), source: current.source === 'history' ? 'manual' : current.source })
}
function close() {
  if (saving.value) return
  if (dirty.value) discarding.value = !discarding.value
  else emit('close')
}
async function save() {
  if (!plan.value || !dirty.value || validation.value || saving.value || discarding.value) return
  const request = revision
  saving.value = true
  saveError.value = false
  try {
    await saveCachePlan(scope.value, plan.value)
    if (revision !== request) return
    app.showSuccess(t('cachePlan.saved'))
    emit('close')
  } catch {
    if (revision === request) saveError.value = true
  } finally {
    if (revision === request) saving.value = false
  }
}

// The customer component receives synthetic usage only. Keep the estimator and its private inputs out of this preview.
const previewLogs = computed(() => [0, 8000, 1000].map((read, i) => ({
  group_id: scope.value, created_at: new Date(i * 60000).toISOString(),
  input_tokens: 10000 - read, cache_read_tokens: read, cache_creation_tokens: 0
})))
const previewPeriod: CachePeriodLoader = async groupId => {
  const settings = plan.value
  if (!settings || groupId !== scope.value) throw new Error('No active preview')
  const logs = previewLogs.value
  const eligible = logs.reduce((n, log) => n + log.input_tokens + log.cache_read_tokens, 0)
  const read = logs.reduce((n, log) => n + log.cache_read_tokens, 0)
  const end = Date.now()
  return {
    group_id: groupId, window_hours: settings.window_hours, include_writes: settings.include_writes,
    start_time: new Date(end - settings.window_hours * 3_600_000).toISOString(), end_time: new Date(end).toISOString(),
    requests: logs.length, eligible_tokens: eligible, read_tokens: read,
    additional_tokens: additionalCacheTokens(eligible, read, settings.target_pct)
  }
}
</script>

<template>
  <BaseDialog :show="show" :title="t(group ? 'cachePlan.title' : 'cachePlan.globalTitle')" width="wide"
    :show-close-button="!saving" @close="close">
    <div data-testid="cache-plan-modal" class="min-w-0 text-ink">
      <p v-if="loading" class="py-10 text-center text-sm text-ink-soft" role="status">{{ t('common.loading') }}</p>
      <div v-else-if="!draft || !plan" class="space-y-3 py-8 text-center">
        <p role="alert" class="text-sm text-status-danger">{{ t('cachePlan.loadFailed') }}</p>
        <button type="button" class="btn btn-secondary btn-sm" data-testid="cache-retry" @click="load">{{ t('common.retry') }}</button>
      </div>
      <fieldset v-else :disabled="saving || discarding" class="min-w-0 space-y-4">
        <div class="space-y-2">
          <div class="flex flex-wrap items-center justify-between gap-2 rounded-lg bg-gray-50 px-3 py-2 text-sm dark:bg-dark-700">
            <div class="flex min-w-0 flex-wrap items-center gap-x-3 gap-y-1">
              <template v-if="group">
                <span class="inline-flex items-center gap-1.5 text-signal">
                  <PlatformIcon :platform="group.platform" size="sm" />
                  {{ t('admin.groups.platforms.' + group.platform, platformLabel(group.platform)) }}
                </span>
                <span class="break-all font-medium">{{ group.name }}</span>
                <span class="text-ink-soft">{{ t('cachePlan.current', { value: group.rate_multiplier }) }}</span>
              </template>
              <span v-else class="inline-flex items-center gap-2 font-medium"><Icon name="globe" size="sm" />{{ t('cachePlan.global') }}</span>
            </div>
            <div role="group" :aria-label="t('cachePlan.scope')" class="flex flex-wrap gap-1 rounded-lg border border-rule p-0.5">
              <button v-for="mode in modes" :key="mode" type="button" :aria-pressed="mode === draft.mode" :data-testid="'cache-mode-' + mode"
                class="rounded-md px-2.5 py-1.5 text-xs font-medium transition-colors"
                :class="draft.mode === mode ? 'bg-white text-signal shadow-sm dark:bg-dark-800' : 'text-ink-soft hover:text-ink'"
                @click="changeMode(mode)">{{ t('cachePlan.' + mode) }}</button>
            </div>
          </div>
          <p class="text-xs leading-relaxed text-ink-soft">{{ t('cachePlan.' + hint) }}</p>
        </div>
        <div class="grid grid-cols-3 gap-1 rounded-lg bg-paper-inset p-1" :class="{ 'sm:grid-cols-6': group }">
          <button v-for="key in (group ? tabs : tabs.slice(0, 3))" :key="key" type="button" :aria-pressed="tab === key"
            :data-testid="'cache-tab-' + key" class="rounded-md px-1 py-2 text-xs font-medium transition-colors sm:text-sm"
            :class="tab === key ? 'bg-white text-ink shadow-sm dark:bg-dark-700' : 'text-ink-soft hover:text-ink'"
            @click="tab = key">{{ t('cachePlan.' + (key === 'history' ? 'historyTab' : key)) }}</button>
        </div>

        <CachePlanCalculator v-show="tab === 'quote' || tab === 'reduction'" :group="group" :plan="plan" :sample="sample"
          :reduction="tab === 'reduction'" :invalid="!!validation" @apply-reduction="applyReduction" @quote="tab = 'quote'"
          @change="changeParameters" @sample="selectSample" @models="tab = 'models'" />

        <section v-if="tab === 'models'" class="space-y-3">
          <div class="flex flex-wrap items-center justify-between gap-2">
            <p class="min-w-0 flex-1 basis-64 text-xs leading-5 text-ink-soft">{{ t('cachePlan.modelHint', { pct: plan.target_pct }) }}</p>
            <button v-if="!inherited" type="button" class="btn btn-secondary btn-sm" data-testid="cache-add-model"
              @click="rules.push({ name: '', pct: plan.target_pct })">
              <Icon name="plus" size="sm" class="mr-1" />{{ t('cachePlan.addModel') }}
            </button>
          </div>
          <p v-if="!displayedRules.length" class="rounded-lg border border-dashed border-rule py-8 text-center text-sm text-ink-soft">{{ t('cachePlan.noModels') }}</p>
          <div v-for="(row, index) in displayedRules" :key="index" class="flex flex-wrap items-end gap-2 border-b border-rule pb-3">
            <label class="min-w-0 flex-1 basis-56">
              <span class="input-label">{{ t('cachePlan.modelName') }}</span>
              <input v-model="row.name" class="input w-full" type="text" autocomplete="off" list="cache-models"
                :disabled="inherited" data-testid="cache-model-name" />
            </label>
            <label class="min-w-0 flex-1 basis-32 sm:max-w-44">
              <span class="input-label">{{ t('cachePlan.modelTarget') }}</span>
              <input v-model.number="row.pct" class="input w-full" type="number" min="0" max="100" step="0.01"
                :disabled="inherited" data-testid="cache-model-target" />
            </label>
            <button type="button" class="btn btn-secondary" :disabled="!!validation" data-testid="cache-try-model" @click="tryModel(row.name)">{{ t('cachePlan.modelTry') }}</button>
            <button v-if="!inherited" type="button" class="btn btn-ghost btn-icon text-status-danger" data-testid="cache-remove-model"
              :aria-label="t('cachePlan.removeModel')" @click="rules.splice(index, 1)"><Icon name="trash" size="sm" /></button>
          </div>
        </section>

        <section v-if="tab === 'history' && group" class="space-y-3">
          <div class="flex flex-wrap items-center gap-3">
            <p class="min-w-0 flex-1 basis-60 text-xs leading-5 text-ink-soft">{{ t('cachePlan.historyNote') }}</p>
            <select v-model.number="range" :aria-label="t('cachePlan.period')" class="input w-auto" data-testid="cache-history-range">
              <option v-for="value in windows" :key="value" :value="value">{{ value === 168 ? t('cachePlan.days') : t('cachePlan.hours', { value }) }}</option>
            </select>
          </div>
          <CachePlanHistory :group-id="group.id" :hours="range" :model="sample.model" @select="selectSample" />
        </section>

        <section v-if="group" v-show="tab === 'simulation'" class="space-y-4">
          <div class="flex items-center justify-between gap-3">
            <div class="space-y-1">
              <h4 class="text-sm font-semibold">{{ t('cachePlan.dynamicTitle') }}</h4>
              <p class="text-xs leading-5 text-ink-soft">{{ t('cachePlan.dynamicHint') }}</p>
            </div>
            <Toggle :model-value="draft.dynamic_enabled" :disabled="!enabled && !draft.dynamic_enabled" :aria-label="t('cachePlan.dynamicTitle')"
              data-testid="cache-dynamic" @update:model-value="setDynamic" />
          </div>
          <p v-if="!enabled" class="text-sm text-status-warning">{{ t('cachePlan.activate') }}</p>
          <template v-else-if="draft.dynamic_enabled">
            <div class="grid grid-cols-2 gap-3">
              <label class="flex min-w-0 flex-col">
                <span class="input-label grow">{{ t('cachePlan.window') }}</span>
                <select v-model.number="draft.window_hours" class="input w-full" data-testid="cache-window">
                  <option v-for="value in windows" :key="value" :value="value">{{ value === 168 ? t('cachePlan.days') : t('cachePlan.hours', { value }) }}</option>
                </select>
              </label>
              <label class="flex min-w-0 flex-col">
                <span class="input-label grow">{{ t('cachePlan.loss') }}</span>
                <input v-model.number="draft.loss_pct" type="number" min="0" max="100" step="0.01" class="input w-full" data-testid="cache-loss" />
              </label>
            </div>
            <p class="text-xs text-ink-soft">{{ t('cachePlan.dynamicNote') }}</p>
            <CachePlanSimulation :target-pct="plan.target_pct" :loss-pct="draft.loss_pct" :hours="draft.window_hours" @select="selectSample" />
          </template>
        </section>

        <section v-if="group && tab === 'preview'" class="space-y-4">
          <div class="flex items-center justify-between gap-3">
            <div class="space-y-1">
              <h4 class="text-sm font-semibold">{{ t('cachePlan.visibility') }}</h4>
              <p class="text-xs leading-5 text-ink-soft">{{ t('cachePlan.visibilityHint') }}</p>
            </div>
            <Toggle v-model="draft.show_to_users" :disabled="!enabled && !draft.show_to_users" :aria-label="t('cachePlan.visibility')" data-testid="cache-visibility" />
          </div>
          <p v-if="!enabled" class="text-sm text-status-warning">{{ t('cachePlan.activate') }}</p>
          <template v-else-if="draft.show_to_users">
            <p class="text-xs text-ink-soft">{{ t('cachePlan.previewExample') }}</p>
            <CachePlanCustomerPreview :groups="[{ id: group.id, name: group.name }]" :logs="previewLogs" :load-period="previewPeriod"
              :previews="[{ group_id: group.id, target_pct: plan.target_pct, include_writes: plan.include_writes, dynamic_enabled: plan.dynamic_enabled }]" />
          </template>
        </section>
      </fieldset>
    </div>
    <template #footer>
      <p v-if="discarding" role="alert" class="mr-auto text-sm text-ink">{{ t('cachePlan.unsaved') }}</p>
      <template v-if="discarding">
        <button type="button" class="btn btn-secondary" data-testid="cache-continue" @click="discarding = false">{{ t('cachePlan.continueEditing') }}</button>
        <button type="button" class="btn btn-danger" data-testid="cache-discard" @click="emit('close')">{{ t('cachePlan.discard') }}</button>
      </template>
      <template v-else>
        <p v-if="validation || saveError" role="alert" class="mr-auto text-xs leading-5 text-status-danger">{{ t('cachePlan.' + (validation || 'saveFailed')) }}</p>
        <p v-else class="mr-auto text-xs leading-5 text-ink-soft">{{ t('cachePlan.note') }}</p>
        <button type="button" class="btn btn-secondary shrink-0" :disabled="saving" data-testid="cache-close" @click="close">{{ t('common.close') }}</button>
        <button type="button" class="btn btn-primary shrink-0" :disabled="!dirty || !!validation || saving" data-testid="cache-save" @click="save">
          {{ t(saving ? 'common.saving' : 'cachePlan.save') }}
        </button>
      </template>
    </template>
  </BaseDialog>
</template>
