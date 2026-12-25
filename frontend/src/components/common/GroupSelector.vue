<template>
  <div>
    <label class="input-label">
      {{ t('admin.users.groups') }}
      <span class="font-normal text-ink-faint">{{ t('common.selectedCount', { count: modelValue.length }) }}</span>
    </label>
    <GroupLoadStatus v-if="groupsState" :state="groupsState" @retry="emit('retry')" />
    <div
      v-else-if="isSearchable"
      class="flex min-h-[44px] items-center gap-2 border border-b-0 border-rule-strong bg-paper-inset px-3 py-2"
    >
      <Icon name="search" size="sm" class="shrink-0 text-ink-faint" />
      <input
        v-model="searchText"
        type="text"
        :placeholder="t('common.searchPlaceholder')"
        class="flex-1 bg-transparent text-ink placeholder:text-ink-faint focus:outline-none"
      />
    </div>
    <div
      v-if="!groupsState"
      :class="[
        'grid max-h-32 grid-cols-2 gap-1 overflow-y-auto border border-rule-strong bg-paper-inset p-2',
        isSearchable ? 'border-t-0' : ''
      ]"
    >
      <label
        v-for="group in filteredGroups"
        :key="group.id"
        class="flex min-h-[36px] cursor-pointer items-center gap-2 border border-transparent bg-surface px-2 py-1.5 transition-colors hover:border-rule-strong"
        :title="group.rate_multiplier == null ? group.name : t('admin.groups.rateAndAccounts', { rate: group.rate_multiplier, count: group.account_count || 0 })"
      >
        <input
          type="checkbox"
          :value="group.id"
          :checked="modelValue.includes(group.id)"
          @change="handleChange(group.id, ($event.target as HTMLInputElement).checked)"
          class="h-3.5 w-3.5 shrink-0 border border-rule-strong bg-surface accent-signal"
        />
        <GroupBadge
          :name="group.name"
          :platform="group.platform"
          :subscription-type="group.subscription_type || undefined"
          :rate-multiplier="group.rate_multiplier == null ? undefined : group.rate_multiplier"
          class="min-w-0 flex-1"
        />
        <span class="shrink-0 font-read text-[0.6875rem] text-ink-faint">{{ group.account_count || 0 }}</span>
      </label>
      <div
        v-if="filteredGroups.length === 0"
        class="col-span-2 py-2 text-center text-sm text-ink-soft"
      >
        {{ t('common.noGroupsAvailable') }}
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import GroupBadge from './GroupBadge.vue'
import GroupLoadStatus from './GroupLoadStatus.vue'
import type { GroupLoadState } from '@/composables/useAdminGroups'
import Icon from '@/components/icons/Icon.vue'
import type { AccountType, Group, GroupPlatform } from '@/types'
import { useAuthStore } from '@/stores'

const { t } = useI18n()
const authStore = useAuthStore()

interface Props {
  modelValue: number[]
  groupsState?: GroupLoadState
  groups: (Group & { account_count?: number })[]
  platform?: GroupPlatform // Optional platform filter
  accountType?: AccountType
  mixedScheduling?: boolean // For antigravity accounts: allow anthropic/gemini groups
  searchable?: boolean | 'auto'
}

const props = withDefaults(defineProps<Props>(), {
  searchable: 'auto'
})
const emit = defineEmits<{
  retry: []
  'update:modelValue': [value: number[]]
}>()

const searchText = ref('')

const isSearchable = computed(() => {
  if (props.searchable === 'auto') return props.groups.length > 5
  return props.searchable
})

// Filter groups by platform if specified
const filteredGroups = computed(() => {
  let result = authStore.isSimpleMode
    ? props.groups.filter((g) => g.platform !== 'composite')
    : props.groups
  if (props.platform) {
    // antigravity 账户启用混合调度后，可选择 anthropic/gemini 分组
    if (props.platform === 'antigravity' && props.mixedScheduling) {
      result = result.filter(
        (g) => g.platform === 'antigravity' || g.platform === 'anthropic' || g.platform === 'gemini' || g.platform === 'composite'
      )
    } else {
      // 默认：只能选择同 platform 的分组；composite 分组可接收任意具体平台账号
      result = result.filter((g) =>
        g.platform === props.platform || g.platform === 'composite' ||
        (g.platform === 'deepseek' && props.platform === 'openai' && props.accountType === 'apikey')
      )
    }
  }
  if (isSearchable.value && searchText.value) {
    const q = searchText.value.toLowerCase()
    result = result.filter(
      (g) => g.name.toLowerCase().includes(q) || g.description?.toLowerCase().includes(q)
    )
  }
  return result
})

watch(
  () => [authStore.isSimpleMode, props.groups, props.modelValue, props.groupsState] as const,
  () => {
    if (props.groupsState || !authStore.isSimpleMode || props.groups.length === 0) return
    const visibleIDs = new Set(props.groups.filter((group) => group.platform !== 'composite').map((group) => group.id))
    const cleaned = props.modelValue.filter((id) => visibleIDs.has(id))
    if (cleaned.length !== props.modelValue.length) emit('update:modelValue', cleaned)
  },
  { immediate: true, deep: true }
)

const handleChange = (groupId: number, checked: boolean) => {
  const newValue = checked
    ? [...props.modelValue, groupId]
    : props.modelValue.filter((id) => id !== groupId)
  emit('update:modelValue', newValue)
}
</script>
