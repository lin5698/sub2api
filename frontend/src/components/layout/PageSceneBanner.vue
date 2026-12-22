<template>
  <header class="scene-sheet-head" :class="{ lake: scene === 'lake' }">
    <div class="flex min-w-0 flex-wrap items-center gap-x-4 gap-y-1">
      <h1 v-if="pageTitle" class="page-title scene-title">{{ pageTitle }}</h1>
      <template v-if="$slots.pageMeta">
        <span class="title-block-meta"><slot name="pageMeta" /></span>
        <p v-if="pageDescription" class="hidden text-sm text-ink-soft sm:block">{{ pageDescription }}</p>
      </template>
    </div>
    <span v-if="timed" class="scene-clock" :class="{ 'glass-inset': scene === 'lake' }">
      <Icon name="clock" size="xs" aria-hidden="true" />
      {{ label }}
    </span>
  </header>
</template>

<script setup lang="ts">
import Icon from '@/components/icons/Icon.vue'
import { theme as scene, timed, label } from '@/composables/useScene'
import { usePageTitle } from '@/composables/usePageTitle'

const { pageTitle, pageDescription } = usePageTitle()
</script>

<style scoped>
/* 壁纸由 AppLayout 铺满，页头只保留标题与时间胶囊。 */
.scene-sheet-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 20px;
  margin-bottom: 20px;
}
.scene-sheet-head .scene-title {
  overflow-wrap: anywhere;
  font-family: var(--font-display);
  line-height: 1.14;
}
.scene-sheet-head.lake .scene-title {
  font-family: var(--font-ui);
  font-size: 30px;
  font-weight: 700;
  letter-spacing: -0.02em;
}
.scene-sheet-head .scene-clock {
  position: static;
  display: inline-flex;
  align-items: center;
  gap: 6px;
  flex-shrink: 0;
  height: 32px;
  padding: 0 13px 0 10px;
  border-radius: 999px;
  color: rgb(var(--ink));
  font-size: 12.5px;
  font-weight: 600;
  font-variant-numeric: tabular-nums;
}
.scene-sheet-head .scene-clock:not(.glass-inset) {
  border: 1px solid rgb(var(--rule));
  background: rgb(var(--surface) / 0.92);
  box-shadow: 0 1px 4px rgb(var(--ink) / 0.12);
}
.scene-sheet-head .scene-clock :deep(svg) {
  color: rgb(var(--signal));
}
@media (max-width: 760px) {
  .scene-sheet-head {
    margin-bottom: 16px;
  }
  .scene-sheet-head.lake .scene-title {
    font-size: 26px;
  }
}
</style>
