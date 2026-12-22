<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { mediaCapabilityKeys, type MediaCapabilityKey, type MediaCapabilities } from '@/api/modelPlaza'

const rules = defineModel<Record<string, MediaCapabilities>>({ required: true })
const { t } = useI18n()
const model = ref('gpt-6.3-astra')
const current = computed(() => rules.value[model.value])

function disabled(key: MediaCapabilityKey) {
  if (!model.value) return true
  if (key === 'local_av' || key === 'local_seek') return current.value?.audio !== true
  return key === 'hosted_stream' && !current.value?.hosted_video
}

function toggle(key: MediaCapabilityKey, event: Event) {
  const updated = { ...current.value, [key]: (event.target as HTMLInputElement).checked }
  // Enabling audio must not revive unverified flags from an imported rule.
  if (current.value?.audio !== true || updated.audio !== true) {
    updated.local_av = false
    updated.local_seek = false
  }
  if (!updated.hosted_video) updated.hosted_stream = false
  rules.value = { ...rules.value, [model.value]: updated }
}

function reset() {
  const next = { ...rules.value }
  delete next[model.value]
  rules.value = next
}
</script>

<template>
  <fieldset class="mt-4 space-y-3 border-t border-rule pt-4">
    <legend class="input-label">{{ t('admin.accounts.openai.mediaTitle') }}</legend>
    <p class="input-hint">{{ t('admin.accounts.openai.mediaHint') }}</p>
    <label class="block text-sm text-ink-soft">
      {{ t('admin.accounts.openai.mediaModel') }}
      <input v-model.trim="model" class="input mt-1 font-mono" placeholder="gpt-6.3-astra" autocomplete="off" />
    </label>
    <div v-if="Object.keys(rules).length" class="flex flex-wrap gap-2">
      <button v-for="(_, name) in rules" :key="name" type="button" class="rounded-md border border-rule px-2 py-1 text-xs"
        :class="name === model ? 'bg-signal text-signal-ink' : 'text-ink-soft'" @click="model = String(name)">{{ name }}</button>
    </div>
    <div class="grid gap-2 sm:grid-cols-2">
      <label v-for="key in mediaCapabilityKeys" :key="key" class="flex items-center gap-2 rounded-lg border border-rule p-2 text-sm text-ink">
        <input type="checkbox" :name="key" :checked="!disabled(key) && current?.[key] === true" class="rounded text-signal"
          :disabled="disabled(key)" @change="toggle(key, $event)" />
        {{ t('admin.accounts.openai.mediaFlags.' + key) }}
      </label>
    </div>
    <p class="input-hint">{{ t('admin.accounts.openai.mediaLocalHint') }}</p>
    <button v-if="current" type="button" class="text-xs text-signal" @click="reset">{{ t('admin.accounts.openai.mediaReset') }}</button>
    <p v-else class="input-hint">{{ t('admin.accounts.openai.mediaDefault') }}</p>
  </fieldset>
</template>
