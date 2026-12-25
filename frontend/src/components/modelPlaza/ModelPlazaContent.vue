<template>
  <div class="plaza space-y-5 text-ink">
    <header class="grid items-center gap-x-8 gap-y-3 md:grid-cols-2">
      <div>
      <h1 :class="embedded ? 'sr-only' : 'text-3xl font-semibold tracking-tight sm:text-4xl'">{{ t('modelPlaza.title') }}</h1>
      <p v-if="response" class="text-sm text-ink-soft" :class="{ 'mt-2': !embedded }">
        {{ t('modelPlaza.description', { models: totalModels, groups: response.groups.length }) }}
      </p>
      <p v-if="!isAuthenticated" class="mt-1 text-xs text-ink-soft">{{ t('modelPlaza.anonymousHint') }}</p>
      </div>
      <div v-if="response" class="flex items-center gap-3 rounded-xl border border-rule-strong bg-surface px-4 shadow-sm focus-within:border-signal focus-within:ring-2 focus-within:ring-signal/20">
        <Icon name="search" size="md" class="shrink-0 text-ink-faint" />
        <input
          v-model="searchQuery" type="search"
          class="h-12 min-w-0 flex-1 border-none bg-transparent text-base outline-none placeholder:text-ink-faint focus:ring-0 sm:text-sm"
          :placeholder="t('modelPlaza.filters.searchHint')" :aria-label="t('modelPlaza.filters.searchPlaceholder')"
        />
      </div>

    </header>

    <div v-if="descriptionHtml" class="plaza-description panel px-5 py-4 text-sm" v-html="descriptionHtml"></div>
    <div v-if="loading" role="status" class="flex min-h-[240px] items-center justify-center">
      <span class="sr-only">{{ t('modelPlaza.loading') }}</span>
      <div class="h-8 w-8 animate-spin rounded-full border-2 border-signal/25 border-t-signal motion-reduce:animate-none"></div>
    </div>
    <div v-else-if="error" role="alert" class="py-8 text-center text-sm">
      <p>{{ t('modelPlaza.loadFailed') }}</p>
      <button type="button" class="mt-3 min-h-11 rounded-lg bg-signal px-5 text-signal-ink hover:opacity-90" @click="$emit('retry')">{{ t('modelPlaza.retry') }}</button>
    </div>
    <template v-else>
      <div v-if="ratesUnavailable && !reference" role="alert" class="rate-notice">
        <span>{{ t('modelPlaza.userRatesUnavailable') }}</span>
        <button type="button" @click="$emit('retry')">{{ t('modelPlaza.retry') }}</button>
      </div>
      <div class="flex flex-wrap items-center justify-between gap-3 border-b border-rule pb-3">
        <div class="inline-flex rounded-xl bg-paper-inset p-1" role="group" :aria-label="t('modelPlaza.scope')">
          <button type="button" class="scope" :aria-pressed="!reference" @click="scope = 'available'">{{ t('modelPlaza.available') }} · {{ totalModels }}</button>
          <button type="button" class="scope" :aria-pressed="reference" @click="scope = 'reference'">{{ t('modelPlaza.reference') }} · {{ references.length }}</button>
        </div>
        <select v-model="mode" class="min-h-11 rounded-lg border border-rule bg-surface px-3 text-sm" :aria-label="t('modelPlaza.billing')">
          <option v-for="(label, key) in modes" :key="key" :value="key">{{ t(label) }}</option>
        </select>
      </div>
      <section v-if="reference" class="space-y-4">
        <p role="status" class="text-sm text-ink-soft">{{ t('modelPlaza.referenceHint', { count: matchedReferences.length }) }}</p>
        <div v-if="matchedReferences.length" class="cards grid gap-4">
          <PlazaModelCard v-for="model in matchedReferences.slice(0, limit)" :key="modelKey(model)" :reference="model" />
        </div>
        <p v-else class="py-8 text-center text-sm text-ink-soft">{{ searchQuery || mode !== 'all' ? t('modelPlaza.noSearchResult') : t('modelPlaza.empty') }}</p>
        <button v-if="limit < matchedReferences.length" type="button" class="mx-auto block min-h-11 rounded-lg border border-rule bg-surface px-5 text-sm font-semibold" @click="limit += 48">{{ t('modelPlaza.loadMore') }}</button>
      </section>
    <div v-else class="catalog grid items-start gap-4" :class="{ list: listView }">
      <button type="button" class="filter-toggle flex min-h-11 items-center justify-center gap-2 rounded-lg border border-rule bg-surface text-sm" :aria-expanded="filtersOpen" :aria-controls="filterId" @click="filtersOpen = !filtersOpen">
        <Icon name="filter" size="sm" />{{ t('modelPlaza.filters.title') }}
        <span v-if="filterCount" class="font-semibold text-signal">{{ filterCount }}</span>
        <Icon :name="filtersOpen ? 'chevronUp' : 'chevronDown'" size="sm" />
      </button>
      <PlazaFilterBar
        :id="filterId"
        v-model:platform="selectedPlatform" v-model:group-id="selectedGroupId" v-model:rate="selectedRate"
        class="filters" :class="{ expanded: filtersOpen }"
        :platforms="platforms" :groups="groupOptions" :rates="rates" :active="active" @reset="reset"
      />
      <div class="min-w-0 space-y-4">
        <div class="flex flex-wrap items-center justify-between gap-2 rounded-xl border border-rule bg-surface px-3 py-2 sm:px-4">
          <div class="flex flex-wrap items-center gap-3 text-sm">
            <span role="status" class="font-semibold">{{ t('modelPlaza.count', { count: cards.length }) }}</span>
            <button v-if="active" type="button" class="text-xs font-medium text-signal" @click="reset">{{ t('modelPlaza.filters.reset') }}</button>
          </div>
          <div class="flex flex-wrap items-center gap-2">
            <select v-if="!listView" v-model="sort" class="h-9 rounded-lg border border-rule bg-surface px-2 text-xs text-ink-soft" :aria-label="t('modelPlaza.sort')">
              <option value="name">{{ t('modelPlaza.byName') }}</option>
              <option value="groups">{{ t('modelPlaza.byGroups') }}</option>
            </select>
            <div class="flex rounded-lg bg-paper-inset p-0.5">
              <button v-for="view in views" :key="view.key" type="button" class="view-button" :aria-pressed="view.list === listView" :title="t(view.key)" :aria-label="t(view.key)" @click="listView = view.list">
                <Icon :name="view.icon" size="md" />
              </button>
            </div>
          </div>
        </div>
        <details class="text-xs leading-relaxed text-ink-soft">
          <summary class="w-fit cursor-pointer font-medium">{{ t('modelPlaza.pricingGuide') }}</summary>
          <p class="mt-2" data-testid="model-plaza-source-price-note">{{ t('modelPlaza.sourcePriceNote') }}</p>
        </details>
        <div v-if="(listView || !cards.length) && filteredGroups.length" class="space-y-5">
          <PlazaGroupSection v-for="group in filteredGroups" :key="group.id" :group="group" can-compare @compare="selectedKey = modelKey($event)" />
        </div>
        <div v-else-if="cards.length" class="cards grid gap-4">
          <PlazaModelCard v-for="card in cards" :key="card.key" :groups="card.groups" @details="selectedKey = card.key" />
        </div>
        <div v-else class="rounded-xl border border-dashed border-rule-strong px-5 py-12 text-center text-sm text-ink-soft">
          <p>{{ active ? t('modelPlaza.noSearchResult') : t('modelPlaza.empty') }}</p>
          <button v-if="active" type="button" class="mt-3 text-signal" @click="reset">{{ t('modelPlaza.filters.reset') }}</button>
        </div>
      </div>
    </div>
    </template>
    <BaseDialog :show="!!selected" :title="t('modelPlaza.details')" width="extra-wide" close-on-click-outside @close="selectedKey = null">
      <div v-if="selected" class="space-y-4">
        <div v-if="priceNotice" role="alert" class="rate-notice">
          <span>{{ t(priceNotice) }}</span>
          <button type="button" @click="$emit('retry')">{{ t('modelPlaza.retry') }}</button>
        </div>
        <PlazaGroupComparison :groups="selected.groups" :comparison="displayComparison" @retry="retryComparison" />
        <details class="space-y-4">
          <summary tabindex="0" class="w-fit cursor-pointer py-2 text-sm font-medium text-signal">{{ t('modelPlaza.fullPrices') }}</summary>
          <p class="text-xs leading-relaxed text-ink-soft">{{ t('modelPlaza.sourcePriceNote') }}</p>
          <PlazaGroupSection v-for="group in selected.groups" :key="group.id" :group="group" />
        </details>
      </div>
    </BaseDialog>
  </div>
</template>

<script setup lang="ts">
import { computed, ref, useId, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { marked } from 'marked'
import DOMPurify from 'dompurify'
import BaseDialog from '@/components/common/BaseDialog.vue'
import { independentRate, mediaRates } from './pricing'
import { platformLabel } from '@/utils/platformColors'
import PlazaModelCard from './PlazaModelCard.vue'
import Icon from '@/components/icons/Icon.vue'
import PlazaFilterBar from './PlazaFilterBar.vue'
import PlazaGroupSection from './PlazaGroupSection.vue'
import PlazaGroupComparison from './PlazaGroupComparison.vue'
import { usePlazaComparison } from './usePlazaComparison'
import type { ModelPlazaGroup, ModelPlazaResponse, PlazaComparison, PlazaModel } from '@/api/modelPlaza'
import { useAuthStore } from '@/stores/auth'

defineEmits<{ retry: [] }>()
const props = defineProps<{
  response: ModelPlazaResponse | null
  loading: boolean
  error?: boolean
  /** 后台形态中顶栏已显示标题，保留语义化标题供读屏使用。 */
  embedded?: boolean
}>()

const { t } = useI18n()
const authStore = useAuthStore()
const isAuthenticated = computed(() => authStore.isAuthenticated)
const ratesUnavailable = computed(() => isAuthenticated.value && props.response?.user_rates_unavailable)

const selectedPlatform = ref<string>('all')
const selectedGroupId = ref<number | 'all'>('all')
const selectedRate = ref<number | 'all'>('all')
const searchQuery = ref('')
const mode = ref('all')
const modes = {
  all: 'modelPlaza.billing', token: 'modelPlaza.tokenUnit', image: 'modelPlaza.table.perImage',
  video: 'modelPlaza.table.perSecond', per_request: 'modelPlaza.table.perRequest'
}
const scope = ref<'available' | 'reference'>()
const references = computed(() => props.response?.reference_models ?? [])
const reference = computed(() => scope.value ? scope.value === 'reference' : !totalModels.value && references.value.length > 0)
const query = computed(() => searchQuery.value.trim().toLowerCase())
const limit = ref(48)
watch([query, mode], () => { limit.value = 48 })
function matches(model: PlazaModel, groupName = '') {
  return (mode.value === 'all' || mode.value === model.pricing?.billing_mode) &&
    (!query.value || [model.name, platformLabel(model.platform), groupName].some(s => s.toLowerCase().includes(query.value)))
}
const matchedReferences = computed(() => references.value.filter(m => matches(m)))

const filterId = useId()
const filtersOpen = ref(false)
const listView = ref(false)
const sort = ref<'name' | 'groups'>('name')
const views = [
  { key: 'modelPlaza.cards', icon: 'grid', list: false },
  { key: 'modelPlaza.list', icon: 'menu', list: true }
] as const
const filterCount = computed(() => [selectedGroupId.value, selectedPlatform.value, selectedRate.value].filter(v => v !== 'all').length)
const active = computed(() => mode.value !== 'all' || filterCount.value > 0 || searchQuery.value.trim() !== '')

function reset() {
  mode.value = 'all'
  selectedPlatform.value = 'all'
  selectedGroupId.value = 'all'
  selectedRate.value = 'all'
  searchQuery.value = ''
}

interface ModelCard {
  key: string
  name: string
  groups: ModelPlazaGroup[]
}
const selectedKey = ref<string | null>(null)

function modelKey(model: PlazaModel) {
  return JSON.stringify([model.platform, model.name])
}

const totalModels = computed(() => new Set(props.response?.groups.flatMap(g => g.models.map(modelKey))).size)

const descriptionHtml = computed(() => {
  const md = props.response?.description?.trim()
  if (!md) return ''
  return DOMPurify.sanitize(marked.parse(md) as string)
})

function effectiveRate(g: ModelPlazaGroup, model: PlazaModel): number {
  return independentRate(model, mediaRates(g)) ?? g.user_rate_multiplier ?? g.rate_multiplier
}
const groupOptions = computed(() => (props.response?.groups ?? []).map(g => ({
  id: g.id, name: g.name,
  options: g.models.flatMap(m => [...new Set([g.platform, m.platform])].map(platform => ({ platform, rate: effectiveRate(g, m) })))
})))
const combinations = computed(() => groupOptions.value.flatMap(g => g.options))
const platforms = computed(() => [...new Set(combinations.value.map(c => c.platform))].sort())
const rates = computed(() => [...new Set(combinations.value.map(c => c.rate))].sort((a, b) => a - b))

/** 刷新后重置已不可选的条件，保留其余筛选。 */
watch(groupOptions, (options) => {
  if (!options.some(g => g.id === selectedGroupId.value)) selectedGroupId.value = 'all'
  if (!platforms.value.includes(selectedPlatform.value)) selectedPlatform.value = 'all'
  const list = rates.value
  if (selectedRate.value !== 'all' && !list.includes(selectedRate.value)) {
    selectedRate.value = 'all'
  }
})

const filteredGroups = computed(() => (props.response?.groups ?? [])
  .filter(g => selectedGroupId.value === 'all' || g.id === selectedGroupId.value)
  .map(g => ({ ...g, models: g.models.filter(m =>
    (selectedPlatform.value === 'all' || g.platform === selectedPlatform.value || m.platform === selectedPlatform.value) &&
    (selectedRate.value === 'all' || effectiveRate(g, m) === selectedRate.value) && matches(m, g.name)
  ) }))
  .filter(g => g.models.length > 0)
)

// 一个分组只保留当前模型，详情和列表复用同一套报价组件。
const cards = computed(() => {
  const index = new Map<string, ModelCard>()
  for (const group of filteredGroups.value) {
    for (const model of group.models) {
      const key = modelKey(model)
      const card: ModelCard = index.get(key) ?? { key, name: model.name, groups: [] }
      card.groups.push({ ...group, models: [model] })
      index.set(key, card)
    }
  }
  for (const card of index.values()) {
    card.groups.sort((a, b) => effectiveRate(a, a.models[0]) - effectiveRate(b, b.models[0]) || a.name.localeCompare(b.name))
  }
  return [...index.values()].sort((a, b) => {
    if (sort.value === 'groups' && a.groups.length !== b.groups.length) return b.groups.length - a.groups.length
    return a.name.localeCompare(b.name)
  })
})

// 只保留键，授权范围或响应刷新时不能继续显示旧报价。
const selected = computed(() => {
  if (props.loading || props.error || reference.value || !selectedKey.value) return null
  return cards.value.find(card => card.key === selectedKey.value) ?? null
})
watch(selected, card => {
  if (!card) selectedKey.value = null
})
const { comparison, retry: retryComparison } = usePlazaComparison(computed(() => selected.value?.groups ?? []))
// 目录和动态估价分开加载。两份价格快照不一致时，不把新金额标成旧币种或旧倍率。
const priceNotice = computed(() => {
  if (ratesUnavailable.value) return 'modelPlaza.userRatesUnavailable'
  const changed = selected.value?.groups.some(group => {
    const quote = comparison.value.quotes.get(group.id)
    return (quote?.currency != null && quote.currency !== (group.models[0].pricing?.currency ?? 'USD')) ||
      (quote?.rate_multiplier != null && quote.rate_multiplier !== (group.user_rate_multiplier ?? group.rate_multiplier))
  })
  return changed ? 'modelPlaza.pricesChanged' : null
})
const displayComparison = computed<PlazaComparison>(() => priceNotice.value
  ? { ...comparison.value, estimates: 'idle', quotes: new Map() }
  : comparison.value)
</script>

<style scoped>
.plaza { container-type: inline-size; }
.rate-notice {
  @apply flex flex-wrap items-center justify-between gap-x-3 rounded-xl border border-rule bg-surface px-4 py-1 text-sm text-ink;
  border-left: 4px solid rgb(var(--status-warning));
}
.rate-notice button { @apply min-h-11 font-semibold text-signal; }
.scope { @apply min-h-10 rounded-lg px-3 text-sm font-medium text-ink-soft; }
.scope[aria-pressed='true'] { @apply bg-surface text-signal shadow-sm; }
.plaza :deep(:focus-visible:not(input)) { outline: 2px solid #3683e7; outline-offset: 2px; }
@media (pointer: coarse) { .plaza :deep(button) { min-height: 44px; } }
.cards { grid-template-columns: repeat(auto-fill, minmax(min(100%, 280px), 1fr)); }
.view-button { @apply flex h-9 w-10 items-center justify-center rounded-md text-ink-soft hover:text-signal; }
.view-button[aria-pressed='true'] { @apply bg-surface text-signal shadow-sm; }
@container (min-width: 940px) {
  .catalog { grid-template-columns: 244px minmax(0, 1fr); }
  .filter-toggle { display: none; }
  .filters { position: sticky; top: 5rem; max-height: calc(100dvh - 6rem); overflow-y: auto; }
}
@container (940px <= width < 1262px) {
  .catalog.list { grid-template-columns: minmax(0, 1fr); }
  .list .filter-toggle { display: flex; }
  .list .filters { position: static; max-height: none; }
  .list .filters:not(.expanded) { display: none; }
}
@container (width < 940px) {
  .filters:not(.expanded) { display: none; }
}

.plaza-description {
  line-height: 1.7;
  overflow-wrap: anywhere;
}

.plaza-description :deep(h1),
.plaza-description :deep(h2),
.plaza-description :deep(h3) {
  @apply mb-2 mt-3 font-semibold text-gray-900 first:mt-0 dark:text-on-signal;
}

.plaza-description :deep(p) {
  @apply mb-2 text-gray-700 last:mb-0 dark:text-dark-200;
}

.plaza-description :deep(a) {
  @apply text-primary-600 underline underline-offset-4 hover:text-primary-700 dark:text-primary-300;
}

.plaza-description :deep(ul) {
  @apply mb-2 list-disc pl-5;
}

.plaza-description :deep(ol) {
  @apply mb-2 list-decimal pl-5;
}

.plaza-description :deep(li) {
  @apply mb-0.5 text-gray-700 dark:text-dark-200;
}

.plaza-description :deep(code) {
  @apply rounded bg-gray-100 px-1.5 py-0.5 font-mono text-xs dark:bg-dark-800;
}

.plaza-description :deep(blockquote) {
  @apply my-2 border-l-4 border-gray-300 pl-3 text-gray-600 dark:border-dark-600 dark:text-dark-300;
}
</style>
