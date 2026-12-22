<template>
  <div class="flex w-full flex-wrap items-center gap-2 sm:w-auto sm:gap-3 lg:gap-2">
    <SearchInput
      :model-value="searchQuery"
      :placeholder="t('admin.accounts.searchAccounts')"
      class="min-w-0 flex-1 sm:w-52 sm:flex-none lg:w-44"
      @update:model-value="$emit('update:searchQuery', $event)"
      @search="$emit('change')"
    />
    <button type="button" class="btn btn-secondary sm:hidden" :aria-expanded="expanded" aria-controls="account-filters" @click="expanded = !expanded">
      {{ t('common.filter') }}<span v-if="activeCount"> ({{ activeCount }})</span>
    </button>
    <div id="account-filters" class="w-full grid-cols-2 gap-2 sm:contents" :class="expanded ? 'grid' : 'hidden'">
      <Select :aria-label="t('admin.accounts.columns.platform')" :model-value="filters.platform" class="col-span-2 min-w-0 sm:col-span-1 sm:w-40 lg:w-36" :options="pOpts" @update:model-value="updatePlatform" @change="$emit('change')" />
      <Select :aria-label="t('admin.accounts.columns.type')" :model-value="filters.type" class="min-w-0 sm:w-40 lg:w-32" :options="tOpts" @update:model-value="updateType" @change="$emit('change')" />
      <Select :aria-label="t('admin.accounts.columns.status')" :model-value="filters.status" class="min-w-0 sm:w-40 lg:w-32" :options="sOpts" @update:model-value="updateStatus" @change="$emit('change')" />
      <Select :aria-label="t('admin.accounts.allPrivacyModes')" :model-value="filters.privacy_mode" class="col-span-2 min-w-0 sm:col-span-1 sm:w-48 lg:w-44" :options="privacyOpts" @update:model-value="updatePrivacyMode" @change="$emit('change')" />
      <Select :aria-label="t('admin.accounts.columns.groups')" :model-value="filters.group" class="col-span-2 min-w-0 sm:w-40 lg:w-32" :options="gOpts" @update:model-value="updateGroup" @change="$emit('change')" />
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, ref } from 'vue'; import { useI18n } from 'vue-i18n'; import Select from '@/components/common/Select.vue'; import SearchInput from '@/components/common/SearchInput.vue'
import type { AdminGroup } from '@/types'
import { CONCRETE_PLATFORM_OPTIONS } from '@/constants/platforms'
const props = defineProps<{ searchQuery: string; filters: Record<string, any>; groups?: AdminGroup[] }>()
const expanded = ref(false)
const activeCount = computed(() => ['platform', 'type', 'status', 'privacy_mode', 'group'].filter(key => props.filters[key]).length)
const emit = defineEmits(['update:searchQuery', 'update:filters', 'change']); const { t } = useI18n()
const updatePlatform = (value: string | number | boolean | null) => { emit('update:filters', { ...props.filters, platform: value }) }
const updateType = (value: string | number | boolean | null) => { emit('update:filters', { ...props.filters, type: value }) }
const updateStatus = (value: string | number | boolean | null) => { emit('update:filters', { ...props.filters, status: value }) }
const updatePrivacyMode = (value: string | number | boolean | null) => { emit('update:filters', { ...props.filters, privacy_mode: value }) }
const updateGroup = (value: string | number | boolean | null) => { emit('update:filters', { ...props.filters, group: value }) }
const pOpts = computed(() => [{ value: '', label: t('admin.accounts.allPlatforms') }, ...CONCRETE_PLATFORM_OPTIONS])
const tOpts = computed(() => [{ value: '', label: t('admin.accounts.allTypes') }, { value: 'oauth', label: t('admin.accounts.oauthType') }, { value: 'setup-token', label: t('admin.accounts.setupToken') }, { value: 'apikey', label: t('admin.accounts.apiKey') }, { value: 'bedrock', label: 'AWS Bedrock' }])
const sOpts = computed(() => [{ value: '', label: t('admin.accounts.allStatus') }, { value: 'active', label: t('admin.accounts.status.active') }, { value: 'inactive', label: t('admin.accounts.status.inactive') }, { value: 'error', label: t('admin.accounts.status.error') }, { value: 'rate_limited', label: t('admin.accounts.status.rateLimited') }, { value: 'temp_unschedulable', label: t('admin.accounts.status.tempUnschedulable') }, { value: 'unschedulable', label: t('admin.accounts.status.unschedulable') }])
const privacyOpts = computed(() => [
  { value: '', label: t('admin.accounts.allPrivacyModes') },
  { value: '__unset__', label: t('admin.accounts.privacyUnset') },
  { value: 'training_off', label: 'Privacy' },
  { value: 'training_set_cf_blocked', label: 'CF' },
  { value: 'training_set_failed', label: 'Fail' }
])
const gOpts = computed(() => [
  { value: '', label: t('admin.accounts.allGroups') },
  { value: 'ungrouped', label: t('admin.accounts.ungroupedGroup') },
  ...(props.groups || []).map(g => ({ value: String(g.id), label: g.name }))
])
</script>
