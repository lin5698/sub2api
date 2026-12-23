<template>
  <section v-if="images.length" class="min-w-0 space-y-2" :aria-label="t('portal.candidates')">
    <header class="flex flex-wrap items-center gap-x-3 gap-y-1 text-sm">
      <strong class="mr-auto">{{ t('portal.candidates') }} · {{ images.length }}</strong>
      <button v-if="images.length > 1" type="button" class="text-signal" @click="compare">{{ t('portal.compare') }}</button>
      <button v-if="canReference" type="button" class="text-signal disabled:opacity-40" :disabled="locked" @click="emit('reference', images[current])">{{ t('portal.asRef') }}</button>
    </header>
    <div class="flex gap-2 overflow-x-auto p-1">
      <div v-for="(url, i) of images" :key="i" class="candidate" :class="{ active: current === i }">
        <button type="button" class="block w-full" :aria-pressed="current === i" :aria-label="t('portal.previewImage') + ' ' + (i + 1)" @click="emit('preview', i)">
          <img :src="url" class="h-16 w-full object-cover" referrerpolicy="no-referrer" alt="" loading="lazy" decoding="async" />
        </button>
        <button type="button" class="pick" :aria-pressed="i === shot.coverIndex" :disabled="locked"
          :aria-label="t('portal.addResult') + ' ' + (i+1)" :title="t(i === shot.coverIndex ? 'portal.unpin' : 'portal.addResult')"
          @click="emit('cover', i)">
          {{ String(i + 1).padStart(2, '0') }}
          <Icon v-if="i === shot.coverIndex" name="checkCircle" size="xs" />
          {{ t(i === shot.coverIndex ? 'portal.coverLabel' : 'portal.pick') }}
        </button>
      </div>
    </div>
    <BaseDialog :show="comparing" :title="t('portal.compare')" width="extra-wide" @close="comparing = false">
      <div class="grid grid-cols-2 gap-3">
        <div v-for="(i, side) in pair" :key="side" class="min-w-0 space-y-3">
          <select v-model.number="pair[side]" class="input" :aria-label="t('portal.candidates') + ' ' + (side + 1)">
            <option v-for="(_, n) in images" :key="n" :value="n" :disabled="pair[1 - side] === n">{{ String(n + 1).padStart(2,'0') }} {{ n === shot.coverIndex ? '· ' + t('portal.coverLabel') : '' }}</option>
          </select>
          <img class="h-[min(48dvh,42vw)] w-full rounded-lg bg-paper-inset object-contain" referrerpolicy="no-referrer" :src="images[i]" :alt="shot.outputPrompts?.[i] || shot.prompt" />
          <p class="line-clamp-3 break-words text-sm text-ink-soft">{{ shot.outputPrompts?.[i] || shot.prompt }}</p>
          <button type="button" class="btn w-full" :class="i === shot.coverIndex ? 'btn-secondary' : 'btn-primary'" :disabled="locked || i === shot.coverIndex" @click="emit('cover', i)">
            {{ t(i === shot.coverIndex ? 'portal.pinned' : 'portal.addResult') }}
          </button>
        </div>
      </div>
    </BaseDialog>
  </section>
</template>
<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import BaseDialog from '@/components/common/BaseDialog.vue'
import Icon from '@/components/icons/Icon.vue'
import type { Shot } from './projects'

const props = defineProps<{ shot: Shot; locked: boolean; canReference: boolean }>()
const emit = defineEmits<{ preview: [index: number]; cover: [index: number]; reference: [url: string] }>()
const { t } = useI18n()
const images = computed(() => props.shot.outputs ?? [])
const current = computed(() => props.shot.previewIndex ?? props.shot.coverIndex ?? 0)
const pair = ref([0, 1])
const comparing = ref(false)
function compare() {
  const left = props.shot.coverIndex ?? current.value
  const right = left === current.value ? (left + 1) % images.value.length : current.value
  pair.value = [left, right]
  comparing.value = true
}
</script>
<style scoped>
.candidate { @apply w-24 shrink-0 overflow-hidden rounded-lg border border-rule bg-surface; }
.candidate.active { @apply border-signal ring-1 ring-signal; }
.candidate:focus-within { outline: 2px solid rgb(var(--signal)); outline-offset: 2px; }
.pick { @apply flex min-h-8 w-full items-center justify-center gap-1 text-xs tabular-nums hover:bg-paper-inset; }
.pick[aria-pressed='true'] { @apply bg-signal font-semibold text-on-signal; }
</style>
