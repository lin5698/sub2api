<template>
  <header v-if="scene === 'lake'" class="scene-sheet-head">
    <h1 v-if="pageTitle" class="page-title scene-title">{{ pageTitle }}</h1>
    <span v-if="timed" class="scene-clock glass-inset">
      <Icon name="clock" size="xs" aria-hidden="true" />
      {{ label }}
    </span>
  </header>
  <header v-else class="scene-head" :class="scene">
    <div v-if="timed" class="scene-frames">
      <img
        v-for="n in visibleFrames"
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
import Icon from '@/components/icons/Icon.vue'
import { theme as scene, timed, frame, visibleFrames, covers, label } from '@/composables/useScene'
import { usePageTitle } from '@/composables/usePageTitle'

const { pageTitle } = usePageTitle()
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
/* 太浩湖：壁纸已由 AppLayout 铺满，页头只留标题与时间胶囊。 */
.scene-sheet-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 20px;
  margin-bottom: 20px;
}
.scene-sheet-head .scene-title {
  font-family: var(--font-ui);
  font-size: 30px;
  font-weight: 700;
  line-height: 1.14;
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
.scene-sheet-head .scene-clock :deep(svg) {
  color: rgb(var(--signal));
}
@media (max-width: 760px) {
  .scene-sheet-head {
    margin-bottom: 16px;
  }
  .scene-sheet-head .scene-title {
    font-size: 26px;
  }
}
</style>
