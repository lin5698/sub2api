<template>
  <div class="relative" ref="containerRef">
    <button
      type="button"
      @click="toggle"
      :title="exact ? '[' + exact.start_time + ', ' + exact.end_time + ')' : undefined"
      :class="['date-picker-trigger', isOpen && 'date-picker-trigger-open']"
    >
      <span class="date-picker-icon">
        <Icon name="calendar" size="sm" />
      </span>
      <span class="date-picker-value">
        {{ displayValue }}
      </span>
      <span class="date-picker-chevron">
        <Icon
          name="chevronDown"
          size="sm"
          :class="['transition-transform duration-200', isOpen && 'rotate-180']"
        />
      </span>
    </button>

    <Transition name="date-picker-dropdown">
      <div v-if="isOpen" class="date-picker-dropdown">
        <!-- Quick presets -->
        <div class="date-picker-presets">
          <button
            v-for="preset in presets"
            :key="preset.value"
            @click="selectPreset(preset)"
            :class="['date-picker-preset', isPresetActive(preset) && 'date-picker-preset-active']"
          >
            {{ t(preset.labelKey) }}
          </button>
        </div>

        <div class="date-picker-divider"></div>

        <!-- Custom date range inputs -->
        <div class="date-picker-custom">
          <div class="date-picker-field">
            <label class="date-picker-label">{{ t('dates.startDate') }}</label>
            <input
              type="date"
              v-model="localStartDate"
              :max="localEndDate || tomorrow()"
              class="date-picker-input"
              @change="onDateChange"
            />
          </div>
          <div class="date-picker-separator">
            <Icon name="arrowRight" size="sm" class="text-ink-faint" />
          </div>
          <div class="date-picker-field">
            <label class="date-picker-label">{{ t('dates.endDate') }}</label>
            <input
              type="date"
              v-model="localEndDate"
              :min="localStartDate"
              :max="tomorrow()"
              class="date-picker-input"
              @change="onDateChange"
            />
          </div>
        </div>

        <!-- Apply button -->
        <div class="date-picker-actions">
          <button
            :disabled="!localStartDate || !localEndDate || localStartDate > localEndDate"
            class="btn btn-primary btn-sm date-picker-apply"
            @click="apply"
          >
            {{ t('dates.apply') }}
          </button>
        </div>
      </div>
    </Transition>
  </div>
</template>

<script setup lang="ts">
import { ref, computed, watch, onMounted, onUnmounted } from 'vue'
import { useI18n } from 'vue-i18n'
import Icon from '@/components/icons/Icon.vue'

interface DatePreset {
  labelKey: string
  value: string
  getRange: () => { start: string; end: string }
}

interface Props {
  startDate: string
  endDate: string
  // A controlled preset distinguishes a rolling interval from identical calendar dates.
  appliedPreset?: string | null
  calendarWeek?: boolean
  exactRange?: { start_time: string; end_time: string }
}

interface Emits {
  (e: 'update:startDate', value: string): void
  (e: 'update:endDate', value: string): void
  (e: 'change', range: { startDate: string; endDate: string; preset: string | null }): void
}

const props = defineProps<Props>()
const emit = defineEmits<Emits>()

const { t, locale } = useI18n()

const isOpen = ref(false)
const containerRef = ref<HTMLElement | null>(null)
const localStartDate = ref(props.startDate)
const localEndDate = ref(props.endDate)
const activePreset = ref<string | null>(null)
const edited = ref(false)
const exact = computed(() => edited.value ? undefined : props.exactRange)

const today = () => formatDateToString(new Date())

// Tomorrow's date - used for max date to handle timezone differences
// When user is in a timezone behind the server, "today" on server might be "tomorrow" locally
const tomorrow = () => {
  const d = new Date()
  d.setDate(d.getDate() + 1)
  return formatDateToString(d)
}

// Helper function to format date to YYYY-MM-DD using local timezone
const formatDateToString = (date: Date): string => {
  const year = date.getFullYear()
  const month = String(date.getMonth() + 1).padStart(2, '0')
  const day = String(date.getDate()).padStart(2, '0')
  return `${year}-${month}-${day}`
}

const presets: DatePreset[] = [
  {
    labelKey: 'dates.today',
    value: 'today',
    getRange: () => {
      const t = today()
      return { start: t, end: t }
    }
  },
  {
    labelKey: 'dates.yesterday',
    value: 'yesterday',
    getRange: () => {
      const d = new Date()
      d.setDate(d.getDate() - 1)
      const yesterday = formatDateToString(d)
      return { start: yesterday, end: yesterday }
    }
  },
  {
    labelKey: 'dates.last24Hours',
    value: 'last24Hours',
    getRange: () => {
      const end = new Date()
      const start = new Date(end.getTime() - 24 * 60 * 60 * 1000)
      return {
        start: formatDateToString(start),
        end: formatDateToString(end)
      }
    }
  },
  {
    labelKey: 'dates.last7Days',
    value: '7days',
    getRange: () => {
      const end = new Date()
      const start = new Date(end)
      if (props.appliedPreset !== undefined && !props.calendarWeek) start.setTime(end.getTime() - 168 * 60 * 60 * 1000)
      else start.setDate(end.getDate() - 6)
      return { start: formatDateToString(start), end: formatDateToString(end) }
    }
  },
  {
    labelKey: 'dates.last14Days',
    value: '14days',
    getRange: () => {
      const end = today()
      const d = new Date()
      d.setDate(d.getDate() - 13)
      const start = formatDateToString(d)
      return { start, end }
    }
  },
  {
    labelKey: 'dates.last30Days',
    value: '30days',
    getRange: () => {
      const end = today()
      const d = new Date()
      d.setDate(d.getDate() - 29)
      const start = formatDateToString(d)
      return { start, end }
    }
  },
  {
    labelKey: 'dates.thisMonth',
    value: 'thisMonth',
    getRange: () => {
      const now = new Date()
      const start = formatDateToString(new Date(now.getFullYear(), now.getMonth(), 1))
      return { start, end: today() }
    }
  },
  {
    labelKey: 'dates.lastMonth',
    value: 'lastMonth',
    getRange: () => {
      const now = new Date()
      const start = formatDateToString(new Date(now.getFullYear(), now.getMonth() - 1, 1))
      const end = formatDateToString(new Date(now.getFullYear(), now.getMonth(), 0))
      return { start, end }
    }
  }
]

const displayValue = computed(() => {
  if (exact.value) {
    const { start_time, end_time } = exact.value
    const start = formatDateToString(new Date(start_time))
    const end = formatDateToString(new Date(end_time))
    const time = (value: string) => new Date(value).toTimeString().slice(0, 8) + (value.match(/\.\d+/)?.[0] ?? '')
    return start + ' ' + time(start_time) + ' → ' + (start === end ? '' : end + ' ') + time(end_time)
  }
  if (activePreset.value) {
    const preset = presets.find((p) => p.value === activePreset.value)
    if (preset) return t(preset.labelKey)
  }

  if (localStartDate.value && localEndDate.value) {
    if (localStartDate.value === localEndDate.value) {
      return formatDate(localStartDate.value)
    }
    return `${formatDate(localStartDate.value)} - ${formatDate(localEndDate.value)}`
  }

  return t('dates.selectDateRange')
})

const formatDate = (dateStr: string): string => {
  const date = new Date(dateStr + 'T00:00:00')
  const dateLocale = locale.value === 'zh' ? 'zh-CN' : 'en-US'
  return date.toLocaleDateString(dateLocale, { month: 'short', day: 'numeric' })
}

const isPresetActive = (preset: DatePreset): boolean => {
  return activePreset.value === preset.value
}

const selectPreset = (preset: DatePreset) => {
  edited.value = true
  const range = preset.getRange()
  localStartDate.value = range.start
  localEndDate.value = range.end
  activePreset.value = preset.value
}

const matchedPreset = () => {
  for (const preset of presets) {
    const range = preset.getRange()
    if (range.start === localStartDate.value && range.end === localEndDate.value) {
      return preset.value
    }
  }
  return null
}

const onDateChange = () => {
  edited.value = true
  activePreset.value = props.appliedPreset === undefined ? matchedPreset() : null
}

const toggle = () => {
  isOpen.value = !isOpen.value
}

const apply = () => {
  if (exact.value) {
    isOpen.value = false
    return
  }
  emit('update:startDate', localStartDate.value)
  emit('update:endDate', localEndDate.value)
  emit('change', {
    startDate: localStartDate.value,
    endDate: localEndDate.value,
    preset: activePreset.value
  })
  isOpen.value = false
}

const handleClickOutside = (event: MouseEvent) => {
  if (containerRef.value && !containerRef.value.contains(event.target as Node)) {
    isOpen.value = false
  }
}

const handleEscape = (event: KeyboardEvent) => {
  if (event.key === 'Escape' && isOpen.value) {
    isOpen.value = false
  }
}

const restoreAppliedRange = () => {
  localStartDate.value = props.startDate
  localEndDate.value = props.endDate
  if (props.exactRange) activePreset.value = null
  else if (props.appliedPreset === undefined) activePreset.value = matchedPreset()
  else activePreset.value = props.appliedPreset
  edited.value = false
}

// Restore the applied range after dismissal, including parent updates from Apply.
watch(isOpen, (open) => {
  if (!open) restoreAppliedRange()
}, { flush: 'post' })
watch(
  () => [props.startDate, props.endDate, props.appliedPreset, props.exactRange],
  restoreAppliedRange,
  { immediate: true }
)

onMounted(() => {
  document.addEventListener('click', handleClickOutside)
  document.addEventListener('keydown', handleEscape)
})

onUnmounted(() => {
  document.removeEventListener('click', handleClickOutside)
  document.removeEventListener('keydown', handleEscape)
})
</script>

<style scoped>
.date-picker-trigger {
  @apply flex items-center gap-2;
  @apply rounded-sm border border-rule-strong bg-surface px-3 py-2 text-sm text-ink;
  @apply transition-colors duration-150;
  @apply focus:border-signal focus:outline-none;
  @apply hover:border-ink-faint;
  @apply cursor-pointer;
  /* 它是个按钮，触屏上必须到 44px；桌面 38px 够用 */
  min-height: var(--touch-min);
}

@media (min-width: 768px) {
  .date-picker-trigger {
    min-height: 0;
  }
}

.date-picker-trigger-open {
  @apply border-signal;
}

.date-picker-icon {
  @apply text-ink-faint;
}

.date-picker-value {
  @apply font-medium;
}

.date-picker-chevron {
  @apply text-ink-faint;
}

.date-picker-dropdown {
  @apply absolute left-0 z-[100] mt-2;
  @apply rounded-sm border border-rule-strong bg-surface;
  @apply overflow-hidden;
  @apply min-w-[320px];
  box-shadow: 0 18px 44px -26px rgb(58 53 48 / 0.42);
}

.date-picker-presets {
  @apply grid grid-cols-2 gap-1 p-2;
}

.date-picker-preset {
  /* 快捷区间是常用操作，触屏上要够 44px；桌面可收紧到 36px */
  @apply rounded-sm px-3 py-1.5 text-xs font-medium text-ink-soft;
  @apply hover:bg-paper-inset hover:text-ink;
  @apply transition-colors duration-150;
  min-height: var(--touch-min);
}

@media (min-width: 768px) {
  .date-picker-preset {
    min-height: 2.25rem;
  }
}

.date-picker-preset-active {
  @apply bg-signal/10 text-ink;
}

.date-picker-divider {
  @apply border-t border-rule;
}

.date-picker-custom {
  @apply flex items-end gap-2 p-3;
}

.date-picker-field {
  @apply flex-1;
}

.date-picker-label {
  @apply mb-1 block text-xs font-medium text-ink-faint;
}

.date-picker-input {
  @apply w-full rounded-sm border border-rule-strong bg-surface px-2 py-1.5 text-ink;
  @apply focus:border-signal focus:outline-none;
  font-size: 16px;
}

.date-picker-input::-webkit-calendar-picker-indicator {
  @apply cursor-pointer opacity-60 hover:opacity-100;
  filter: invert(0.5);
}

.dark .date-picker-input::-webkit-calendar-picker-indicator {
  filter: none;
}

.date-picker-separator {
  @apply flex items-center justify-center pb-1;
}

.date-picker-actions {
  @apply flex justify-end p-2 pt-0;
}

/* Dropdown animation */
.date-picker-dropdown-enter-active,
.date-picker-dropdown-leave-active {
  transition: opacity var(--motion-base) var(--ease-cut), transform var(--motion-base) var(--ease-cut);
}

.date-picker-dropdown-enter-from,
.date-picker-dropdown-leave-to {
  opacity: 0;
  transform: translateY(-8px);
}
</style>
