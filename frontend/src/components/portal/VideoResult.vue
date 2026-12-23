<template>
  <article class="min-w-0 space-y-3 rounded-xl border border-rule bg-surface p-3 text-sm text-ink">
    <header class="flex flex-wrap items-center justify-between gap-2">
      <strong class="flex min-w-0 max-w-full items-start gap-1.5">
        <Icon name="play" size="sm" class="mt-0.5 shrink-0" />
        <span class="min-w-0 [overflow-wrap:anywhere]">{{ job.request.model }}</span>
      </strong>
      <button v-if="linked" type="button" class="text-signal" @click="emit('locate')">{{ t('mediaCanvas.back') }} ↗</button>
    </header>
    <p class="line-clamp-2 break-words text-ink-soft" :title="job.request.prompt">{{ job.request.prompt }}</p>
    <template v-if="job.url">
      <video :src="job.url" controls playsinline preload="metadata" class="mx-auto max-h-[44dvh] w-full rounded-lg bg-black" />
      <div class="flex flex-wrap gap-2">
        <button type="button" class="btn btn-secondary flex-1" @click="emit('view')">{{ t('mediaCanvas.view') }}</button>
        <a class="btn btn-primary flex-1" :href="job.url" :download="job.filename"><Icon name="download" size="sm" />{{ t('mediaCanvas.download') }}</a>
      </div>
    </template>
    <div v-else class="space-y-2 rounded-lg bg-paper-inset p-3">
      <p role="status">{{ t('mediaCanvas.' + job.state) }}</p>
      <button v-if="job.state === 'waiting'" type="button" class="btn btn-secondary" @click="emit('stop')">{{ t('mediaCanvas.cancel') }}</button>
      <button v-else-if="job.taskId" type="button" class="btn btn-secondary" :disabled="busy" @click="emit('resume')">{{ t('mediaCanvas.resume') }}</button>
      <RouterLink v-else to="/usage" class="block text-signal">{{ t('portal.usage') }} ↗</RouterLink>
    </div>
  </article>
</template>
<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import Icon from '@/components/icons/Icon.vue'
import type { StoredMediaJob } from '@/components/mediaCanvas/useMediaJobs'

defineProps<{ job: StoredMediaJob & { url?: string }; busy: boolean; linked?: boolean }>()
const emit = defineEmits<{ stop: []; resume: []; locate: []; view: [] }>()
const { t } = useI18n()
</script>
