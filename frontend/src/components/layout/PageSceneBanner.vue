<template>
  <header class="scene-head" :class="scene">
    <div v-if="timed" class="scene-frames">
      <img
        v-for="n in frames"
        :key="n"
        :src="'/gateway/' + scene + (n - 1) + '.webp'"
        alt=""
        class="scene-media"
        :style="{
          opacity: n - 1 === frame.a ? 1 : n - 1 === frame.b ? frame.mix : 0,
          zIndex: n - 1 === frame.a ? 1 : 2
        }"
      />
    </div>
    <img v-else :src="covers[scene]" alt="" class="scene-media" />
    <span v-if="timed" class="scene-clock">
      <Icon name="clock" size="xs" aria-hidden="true" />
      {{ label }}
    </span>
    <div class="scene-head-text">
      <h1 v-if="pageTitle" class="page-title scene-title">{{ pageTitle }}</h1>
    </div>
  </header>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import Icon from '@/components/icons/Icon.vue'
import { theme as scene, timed, frame, covers, label } from '@/composables/useScene'
import { usePageTitle } from '@/composables/usePageTitle'

const { pageTitle } = usePageTitle()
const frames = computed(() =>
  frame.value.a === frame.value.b ? [frame.value.a + 1] : [frame.value.a + 1, frame.value.b + 1]
)
</script>

<style scoped>
.scene-head {
  position: relative;
  display: flex;
  align-items: flex-end;
  min-height: 148px;
  margin-bottom: 22px;
  overflow: hidden;
  border: 1px solid rgb(var(--rule));
  border-radius: 5px;
  background: rgb(var(--paper-inset));
  isolation: isolate;
}
.scene-frames,
.scene-media {
  position: absolute;
  inset: 0;
  display: block;
  width: 100%;
  height: 100%;
}
.scene-media {
  object-fit: cover;
  object-position: center 50%;
}
.scene-head.sunset .scene-media {
  object-position: center 36%;
}
.scene-head.tide .scene-media {
  object-position: center 58%;
}
.scene-head.lake .scene-media {
  object-position: center 62%;
}
/* 左侧纸色渐隐承托标题：标题始终是 --ink，不拿白字压图。 */
.scene-head::after {
  content: '';
  position: absolute;
  inset: 0;
  z-index: 3;
  background: linear-gradient(
    90deg,
    rgb(var(--paper) / 0.98) 0%,
    rgb(var(--paper) / 0.94) 24%,
    rgb(var(--paper) / 0.62) 44%,
    rgb(var(--paper) / 0.14) 64%,
    transparent 78%
  );
}
.scene-head-text {
  position: relative;
  z-index: 4;
  max-width: 40%;
  padding: 0 26px 20px;
}
.scene-title {
  overflow-wrap: anywhere;
  font-size: clamp(1.5rem, 1.2rem + 1vw, 2rem);
  line-height: 1.1;
}
.scene-clock {
  position: absolute;
  z-index: 4;
  top: 14px;
  right: 14px;
  display: inline-flex;
  align-items: center;
  gap: 6px;
  height: 28px;
  padding: 0 11px 0 9px;
  border: 1px solid rgb(var(--rule));
  border-radius: 999px;
  background: rgb(var(--surface) / 0.92);
  color: rgb(var(--ink));
  font-size: 12.5px;
  font-weight: 600;
  font-variant-numeric: tabular-nums;
  box-shadow: 0 1px 4px rgb(var(--ink) / 0.12);
}
.scene-clock :deep(svg) {
  color: rgb(var(--signal));
}
@media (max-width: 639px) {
  .scene-head {
    min-height: 112px;
    margin-bottom: 16px;
  }
  .scene-head-text {
    padding: 8px 0 12px 16px;
  }
  .scene-title {
    font-size: clamp(1.25rem, 6vw, 1.5rem);
  }
}
</style>
