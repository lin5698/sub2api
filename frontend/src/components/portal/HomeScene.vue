<template>
  <div class="scene" :class="[theme, { paused }]" aria-hidden="true">
    <div v-if="theme === 'lake'" class="frames">
      <img
        v-for="n in visibleFrames"
        :key="n"
        :src="'/gateway/lake' + (n - 1) + '.webp'"
        alt=""
        :style="{
          opacity: n - 1 === frame.a ? 1 : n - 1 === frame.b ? frame.mix : 0,
          zIndex: n - 1 === frame.a ? 1 : 2
        }"
      />
    </div>
    <SceneArt v-else />
  </div>
</template>
<script setup lang="ts">
import { theme, paused, frame, visibleFrames } from '@/composables/useScene'
import SceneArt from './SceneArt.vue'
</script>
<style scoped>
.scene,
.frames,
.scene img {
  position: absolute;
  inset: 0;
  width: 100%;
  height: 100%;
  overflow: hidden;
}
.scene {
  background: rgb(var(--gateway-navy));
  z-index: -1;
}
.scene :deep(.scene-bg) {
  filter: brightness(0.52) saturate(1.05);
}
.scene::after {
  content: '';
  position: absolute;
  inset: 0;
  z-index: 4;
  background: linear-gradient(90deg, rgb(var(--gateway-navy) / 0.92), rgb(var(--gateway-navy) / 0.62) 42%, rgb(var(--gateway-navy) / 0.16) 78%);
}
.scene.lake::after {
  background: linear-gradient(90deg, #011b34ed, #022340a8 39%, transparent 75%);
}
@media (prefers-reduced-motion: no-preference) {
  .frames {
    animation: drift 18s ease-in-out infinite alternate;
  }
  .paused .frames {
    animation-play-state: paused;
  }
}
@keyframes drift {
  to {
    transform: scale(1.045);
  }
}
.scene.compact {
  z-index: 0;
  pointer-events: none;
}
.scene.compact img {
  object-fit: cover;
  object-position: center 55%;
}
.scene.compact::after {
  background: linear-gradient(90deg, #021c32ed, #021c3299 48%, #021c3240);
}
@media (max-width: 767px) {
  .scene:not(.compact) .frames {
    inset: auto 0 0 auto;
    height: 55%;
    width: 115%;
    mask-image: linear-gradient(transparent, #000 48%);
  }
  .scene:not(.compact) :deep(.scene-bg) {
    top: 40%;
    mask-image: linear-gradient(transparent, #000 50%);
  }
  .scene:not(.compact)::after {
    background: linear-gradient(180deg, rgb(var(--gateway-navy) / 0.96), rgb(var(--gateway-navy) / 0.72) 45%, rgb(var(--gateway-navy) / 0.35));
  }
  .scene.lake:not(.compact)::after {
    background: none;
  }
}
</style>
