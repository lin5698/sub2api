<template>
  <p v-if="loading" role="status" class="py-8 text-center text-sm text-ink-soft">{{ t('common.loading') }}</p>
  <div v-else-if="error" role="alert" class="card flex flex-wrap items-center justify-between gap-3 p-5">
    <span>{{ error }}</span>
    <button class="btn btn-secondary btn-sm" @click="load">{{ t('common.retry') }}</button>
  </div>
  <form v-else-if="draft" @submit.prevent="save">
    <fieldset :disabled="saving" class="min-w-0 space-y-5">
      <section class="card space-y-3 p-5">
        <label for="guard-mode" class="block font-semibold text-ink">{{ t('affiliateGuard.policy.mode') }}</label>
        <select id="guard-mode" v-model="draft.mode" class="input max-w-xs" aria-describedby="guard-mode-hint">
          <option v-for="mode in ['off', 'observe', 'enforce']" :key="mode" :value="mode">
            {{ t('affiliateGuard.modes.' + mode) }}
          </option>
        </select>
        <p id="guard-mode-hint" class="text-sm text-ink-soft" aria-live="polite">{{ t('affiliateGuard.modeHints.' + draft.mode) }}</p>
      </section>
      <section v-for="group in fieldGroups" :key="group.name" class="card space-y-4 p-5">
        <div>
          <h3 class="font-semibold text-ink">{{ t('affiliateGuard.policy.' + group.name) }}</h3>
          <p :id="group.name + '-hint'" class="mt-1 text-sm text-ink-soft">{{ t('affiliateGuard.policy.' + group.name + 'Hint') }}</p>
        </div>
        <div class="grid gap-4 sm:grid-cols-2">
          <div v-for="key in group.fields" :key="key">
            <label :for="key" class="mb-1 block text-sm font-medium text-ink">{{ t('affiliateGuard.fields.' + key) }}</label>
            <input
              :id="key" v-model="draft[key]" class="input" type="text" autocomplete="off"
              :inputmode="group.name === 'budgets' ? 'decimal' : 'numeric'"
              :placeholder="key === 'window_days' ? undefined : t('affiliateGuard.policy.unlimited')"
              :aria-invalid="!!errors[key]"
              :aria-describedby="errors[key] ? key + '-error' : group.name + '-hint'"
            />
            <p v-if="errors[key]" :id="key + '-error'" role="alert" class="mt-1 text-xs text-red-600 dark:text-red-400">
              {{ errors[key] }}
            </p>
          </div>
          <div v-if="group.name === 'devices'">
            <label for="register_action" class="mb-1 block text-sm font-medium text-ink">{{ t('affiliateGuard.policy.registerAction') }}</label>
            <select id="register_action" v-model="draft.register_action" class="input">
              <option value="review">{{ t('affiliateGuard.policy.review') }}</option>
              <option value="block">{{ t('affiliateGuard.policy.block') }}</option>
            </select>
          </div>
        </div>
      </section>
      <section class="card px-5 py-2">
        <h3 class="py-3 font-semibold text-ink">{{ t('affiliateGuard.policy.rules') }}</h3>
        <div v-for="key in toggles" :key="key" class="flex items-center justify-between gap-4 border-t border-rule py-3">
          <div>
            <p :id="key + '-label'" class="text-sm font-medium text-ink">{{ t('affiliateGuard.fields.' + key) }}</p>
            <p :id="key + '-hint'" class="mt-1 text-sm text-ink-soft">{{ t('affiliateGuard.hints.' + key) }}</p>
          </div>
          <Toggle v-model="draft[key]" :aria-labelledby="key + '-label'" :aria-describedby="key + '-hint'" />
        </div>
      </section>
      <div class="flex justify-end">
        <button type="submit" class="btn btn-primary" :disabled="!valid || saving">
          {{ t(saving ? 'common.saving' : 'common.save') }}
        </button>
      </div>
    </fieldset>
  </form>
  <TotpStepUpDialog :controller="stepUp" />
</template>

<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { guardAPI, type GuardPolicy } from '@/api/admin/guard'
import TotpStepUpDialog from '@/components/auth/TotpStepUpDialog.vue'
import Toggle from '@/components/common/Toggle.vue'
import { isStepUpCancelled, useStepUp } from '@/composables/useStepUp'
import { useAppStore } from '@/stores/app'
import { extractApiErrorMessage } from '@/utils/apiError'

const { t } = useI18n()
const store = useAppStore()
const stepUp = useStepUp()
const fieldGroups = [
  { name: 'devices', fields: ['register_limit', 'login_limit', 'window_days'] },
  { name: 'budgets', fields: ['inviter_limit_7d', 'site_limit_24h'] },
] as const
const toggles = ['review_shared_device', 'review_refund_cluster', 'review_first', 'allow_redeem', 'allow_admin_credit'] as const
type Field = typeof fieldGroups[number]['fields'][number]
type Draft = Omit<GuardPolicy, Field> & Record<Field, string>
const draft = ref<Draft | null>(null)
const loading = ref(true)
const error = ref('')
const saving = ref(false)

// Avoid exponent notation when loading small credit limits (e.g. 1e-8).
function limitText(value: number | null): string {
  if (value === null) return ''
  return value.toLocaleString('en-US', { useGrouping: false, maximumFractionDigits: 8 })
}

function edit(policy: GuardPolicy): Draft {
  return {
    ...policy,
    register_limit: limitText(policy.register_limit),
    login_limit: limitText(policy.login_limit),
    window_days: limitText(policy.window_days),
    inviter_limit_7d: limitText(policy.inviter_limit_7d),
    site_limit_24h: limitText(policy.site_limit_24h),
  }
}

async function load() {
  loading.value = true
  error.value = ''
  try {
    draft.value = edit(await guardAPI.getPolicy())
  } catch (err) {
    error.value = extractApiErrorMessage(err, t('affiliateGuard.loadFailed'))
  } finally {
    loading.value = false
  }
}

const errors = computed(() => {
  const result: Partial<Record<Field, string>> = {}
  if (!draft.value) return result
  for (const group of fieldGroups) {
    for (const key of group.fields) {
      const text = draft.value[key].trim()
      if (!text && key !== 'window_days') continue
      const value = Number(text)
      if (group.name === 'budgets') {
        if (!/^[0-9]+(?:[.][0-9]{1,8})?$/.test(text) || value > 100000000) result[key] = t('affiliateGuard.invalid.credit')
      } else if (!/^[0-9]+$/.test(text) || value < 1 || value > (key === 'window_days' ? 90 : 100000)) {
        result[key] = t(key === 'window_days' ? 'affiliateGuard.invalid.window' : 'affiliateGuard.invalid.limit')
      }
    }
  }
  return result
})
const valid = computed(() => !!draft.value && !Object.keys(errors.value).length)

function optionalNumber(value: string) {
  return value.trim() === '' ? null : Number(value)
}

async function save() {
  const current = draft.value
  if (!current || !valid.value || saving.value) return
  const policy: GuardPolicy = {
    ...current,
    register_limit: optionalNumber(current.register_limit),
    login_limit: optionalNumber(current.login_limit),
    window_days: Number(current.window_days),
    inviter_limit_7d: optionalNumber(current.inviter_limit_7d),
    site_limit_24h: optionalNumber(current.site_limit_24h),
  }
  saving.value = true
  try {
    draft.value = edit(await stepUp.run(() => guardAPI.savePolicy(policy)))
    store.showSuccess(t('common.saved'))
  } catch (err) {
    if (!isStepUpCancelled(err)) {
      store.showError(extractApiErrorMessage(err, t('affiliateGuard.saveFailed'), {
        STEP_UP_TOTP_NOT_ENABLED: t('stepUp.notEnabled'),
        STEP_UP_ADMIN_API_KEY_FORBIDDEN: t('stepUp.adminApiKeyForbidden'),
      }))
    }
  } finally {
    saving.value = false
  }
}

onMounted(load)
onUnmounted(stepUp.onCancel)
</script>
