<template>
  <div :class="home ? 'controls' : 'scene-button'">
    <button
      type="button"
      class="scene-trigger"
      :aria-label="t('portal.theme')"
      :title="t('portal.theme')"
      aria-haspopup="dialog"
      @click="picker?.showModal()"
    >
      ◉ <span v-if="home || expanded">{{ t('portal.theme') }}</span>
    </button>
    <template v-if="home && !isClassic">
      <button
        class="home-chip motion-reduce:hidden"
        :aria-label="t(paused ? 'portal.resume' : 'portal.pause')"
        @click="paused = !paused"
      >
        {{ paused ? '▶' : 'Ⅱ' }}
      </button>
      <div v-if="timed" class="home-chip clock">
        <output>{{ label }}</output>
        <input
          :value="minutes"
          @input="manual = ($event.target as HTMLInputElement).valueAsNumber"
          type="range"
          min="0"
          max="1439"
          :aria-label="t('portal.preview')"
          :aria-valuetext="label"
        />
        <button :aria-pressed="manual === null" @click="manual = null">{{ t('portal.follow') }}</button>
      </div>
    </template>
  </div>
  <dialog
    ref="picker"
    @keydown.esc.stop
    :aria-label="t('portal.theme')"
    class="picker m-auto max-h-[92dvh] w-[min(94vw,760px)] overflow-y-auto rounded-2xl border border-rule bg-surface p-5 text-ink shadow-xl backdrop:bg-ink/50"
  >
    <div class="mb-4 flex items-center justify-between">
      <strong>{{ t('portal.theme') }}</strong>
      <button class="btn btn-ghost btn-icon" :aria-label="t('common.close')" @click="picker?.close()">
        <Icon name="x" size="sm" />
      </button>
    </div>

    <div class="theme-block">
      <span class="theme-block-title">{{ t('portal.appearance') }}</span>
      <div class="seg" role="radiogroup" :aria-label="t('portal.appearance')">
        <button
          v-for="choice in appearanceChoices"
          :key="choice"
          type="button"
          role="radio"
          class="seg-item"
          :class="{ on: appearance === choice }"
          :aria-checked="appearance === choice"
          @click="setAppearance(choice)"
        >
          {{ t(choice === 'system' ? 'portal.system' : choice === 'light' ? 'nav.lightMode' : 'nav.darkMode') }}
        </button>
      </div>
    </div>

    <div v-if="!isClassic && timed" class="theme-block mt-3">
      <span class="theme-block-title">{{ t('portal.time') }}</span>
      <div class="clock-row">
        <output class="clock-out"><Icon name="clock" size="sm" />{{ label }}</output>
        <input
          class="clock-range"
          :value="minutes"
          :style="{ '--fill': (minutes / 1439) * 100 + '%' }"
          @input="manual = ($event.target as HTMLInputElement).valueAsNumber"
          type="range"
          min="0"
          max="1439"
          :aria-label="t('portal.preview')"
          :aria-valuetext="label"
        />
        <button
          type="button"
          class="follow-btn"
          :class="{ on: manual === null }"
          :aria-pressed="manual === null"
          @click="manual = null"
        >
          {{ t('portal.follow') }}
        </button>
      </div>
    </div>

    <div class="scene-grid mt-4">
      <button
        v-for="sc in scenes"
        :key="sc.key"
        type="button"
        class="scene-card"
        :data-scene="sc.key"
        :class="{ on: !isClassic && theme === sc.key }"
        :aria-pressed="!isClassic && theme === sc.key"
        @click="select(sc.key)"
      >
        <span class="sc-cover" aria-hidden="true">
          <img v-if="sc.key === 'lake'" :src="'/gateway/lake' + frameIndex + '.webp'" alt="" loading="lazy" />
          <span v-else class="sc-art" :class="['art-' + sc.key, sc.key === 'tide' ? 'tide-f' + frameIndex : '']"></span>
          <span v-if="!isClassic && theme === sc.key" class="sc-check"><Icon name="check" size="xs" /></span>
        </span>
        <span v-if="sc.key === 'lake'" class="sc-strip" aria-hidden="true">
          <img
            v-for="n in 5"
            :key="n"
            :src="'/gateway/lake' + (n - 1) + '.webp'"
            :class="{ on: n - 1 === frameIndex }"
            alt=""
            loading="lazy"
          />
        </span>
        <span v-else-if="sc.key === 'tide'" class="sc-strip" aria-hidden="true">
          <i v-for="n in 5" :key="n" :class="['tide-f' + (n - 1), { on: n - 1 === frameIndex }]"></i>
        </span>
        <span class="sc-foot">
          <span class="sc-name">{{ t('portal.' + sc.key) }}</span>
          <span v-if="sc.timed" class="sc-time"><Icon name="clock" size="xs" />{{ t('portal.local') }}</span>
        </span>
      </button>
    </div>

    <button
      type="button"
      data-interface="classic"
      class="mt-3 flex w-full items-center gap-3 rounded-lg border border-rule p-2 text-sm aria-pressed:ring-2 aria-pressed:ring-signal"
      :aria-pressed="isClassic"
      @click="selectClassic"
    >
      <svg aria-hidden="true" class="h-9 w-16" viewBox="0 0 64 36" fill="none">
        <rect width="64" height="36" rx="4" fill="rgb(var(--paper-inset))" />
        <path d="M2 3h13v30H2zM17 3h45v6H17zM17 11h21v10H17zM40 11h22v10H40zM17 23h45v10H17z" fill="rgb(var(--surface))" />
        <path d="M5 7h6M5 13h8M21 15h7M44 15h8M21 30l9-3 8 2 9-4 10 2" stroke="rgb(var(--signal))" stroke-width="2" stroke-linecap="round" />
      </svg>
      {{ t('portal.classic') }}
      <span v-if="isClassic" class="ml-auto text-signal" aria-hidden="true">✓</span>
    </button>

    <div v-if="!home && !isClassic" class="mt-4 flex flex-wrap items-center gap-3 text-sm">
      <button
        class="btn btn-ghost btn-sm motion-reduce:hidden"
        :aria-label="t(paused ? 'portal.resume' : 'portal.pause')"
        @click="paused = !paused"
      >
        {{ t(paused ? 'portal.resume' : 'portal.pause') }}
      </button>
    </div>
  </dialog>
</template>
<script setup lang="ts">
import { ref } from 'vue'
import { useI18n } from 'vue-i18n'
import Icon from '@/components/icons/Icon.vue'
import { theme, paused, manual, timed, minutes, label, frameIndex, sceneKeys, choose, type SceneKey } from '@/composables/useScene'
import { isClassic, setClassic } from '@/composables/useInterface'
import { appearance, setAppearance } from '@/composables/useTheme'
const props = defineProps<{ home?: boolean; expanded?: boolean }>()
const { t } = useI18n()
const picker = ref<HTMLDialogElement>()
const appearanceChoices = ['system', 'light', 'dark'] as const
const scenes = sceneKeys.map((key) => ({
  key,
  timed: key === 'tide' || key === 'lake'
}))
function selectClassic() {
  picker.value?.close()
  setClassic(true)
}
function select(key: SceneKey) {
  if (!isClassic.value || key !== theme.value) choose(key)
  setClassic(false)
  if (props.home || !timed.value) picker.value?.close()
}
</script>
<style scoped>
.scene-button > button {
  display: flex;
  align-items: center;
  justify-content: center;
  gap: 0.5rem;
  min-width: 2.5rem;
  min-height: 2.5rem;
  font-size: 1.2rem;
}
.scene-button .scene-trigger {
  color: inherit;
}
.scene-button span {
  font-size: 0.9rem;
}
.controls,
.clock {
  display: flex;
  align-items: center;
  gap: 0.4rem;
  flex-wrap: wrap;
}
.clock-row {
  display: flex;
  align-items: center;
  gap: 12px;
  flex: 1 1 280px;
  min-width: 0;
}
.controls {
  position: absolute;
  bottom: 1rem;
  right: 5%;
  max-width: 90%;
  justify-content: flex-end;
  font-size: 13px;
}
.controls > .scene-trigger,
.home-chip {
  background: rgb(var(--surface) / 0.92);
  border: 1px solid rgb(var(--rule));
  border-radius: 2rem;
  padding: 0.5rem 0.8rem;
  color: rgb(var(--ink));
  min-height: 38px;
}
.controls > .scene-trigger:hover,
.home-chip:hover {
  color: rgb(var(--signal));
}
.home-chip button {
  color: rgb(var(--ink-soft));
}
.home-chip button:hover,
.home-chip button[aria-pressed='true'] {
  color: rgb(var(--signal));
}
.home-chip input {
  width: clamp(74px, 11vw, 150px);
  accent-color: rgb(var(--signal));
}
.theme-block {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 20px;
  padding: 13px 16px;
  border: 1px solid rgb(var(--rule));
  border-radius: 5px;
  background: rgb(var(--paper-inset));
}
.theme-block-title {
  font-size: 13px;
  font-weight: 600;
  color: rgb(var(--ink-soft));
}
.seg {
  display: inline-flex;
  border: 1px solid rgb(var(--rule-strong));
  border-radius: 5px;
  overflow: hidden;
  background: rgb(var(--surface));
}
.seg-item {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  height: 34px;
  padding: 0 14px;
  border: 0;
  border-left: 1px solid rgb(var(--rule));
  background: transparent;
  font-size: 13px;
  color: rgb(var(--ink-soft));
}
.seg-item:first-child {
  border-left: 0;
}
.seg-item:hover {
  color: rgb(var(--ink));
}
.seg-item.on {
  background: rgb(var(--signal));
  color: rgb(var(--signal-ink));
  font-weight: 600;
}
.clock-out {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  min-width: 64px;
  font-size: 14px;
  font-weight: 600;
  font-variant-numeric: tabular-nums;
  color: rgb(var(--ink));
}
.clock-out svg {
  color: rgb(var(--signal));
}
.clock-range {
  flex: 0 1 280px;
  min-width: 0;
  width: 280px;
  margin: 0;
  accent-color: rgb(var(--signal));
}
@media (max-width: 639px) {
  .clock-row {
    flex-wrap: wrap;
  }
}
.follow-btn {
  display: inline-flex;
  align-items: center;
  height: 34px;
  padding: 0 14px;
  border: 1px solid rgb(var(--rule-strong));
  border-radius: 5px;
  background: rgb(var(--surface));
  font-size: 13px;
  color: rgb(var(--ink-soft));
}
.follow-btn:hover {
  color: rgb(var(--ink));
}
.follow-btn.on {
  border-color: rgb(var(--signal));
  background: rgb(var(--signal));
  color: rgb(var(--signal-ink));
  font-weight: 600;
}
.scene-grid {
  display: grid;
  grid-template-columns: repeat(5, minmax(0, 1fr));
  gap: 12px;
}
@media (max-width: 1023px) {
  .scene-grid {
    grid-template-columns: repeat(3, minmax(0, 1fr));
  }
}
@media (max-width: 639px) {
  .scene-grid {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }
  .theme-block {
    flex-wrap: wrap;
    gap: 10px;
  }
}
.scene-card {
  position: relative;
  display: flex;
  flex-direction: column;
  gap: 8px;
  padding: 8px 8px 10px;
  border: 1px solid rgb(var(--rule));
  border-radius: 6px;
  background: rgb(var(--surface));
  text-align: left;
  color: rgb(var(--ink));
}
.scene-card:hover {
  border-color: rgb(var(--rule-strong));
}
.scene-card.on {
  border-color: rgb(var(--signal));
  box-shadow: inset 0 0 0 1px rgb(var(--signal));
}
.sc-cover {
  position: relative;
  display: block;
  aspect-ratio: 16 / 10;
  border: 1px solid rgb(var(--rule));
  border-radius: 4px;
  overflow: hidden;
  background: rgb(var(--paper-inset));
}
.sc-cover img {
  display: block;
  width: 100%;
  height: 100%;
  object-fit: cover;
}
.sc-art {
  position: absolute;
  inset: 0;
  display: block;
}
.art-blue {
  background: linear-gradient(180deg, #0f6cbd 0 16%, #e5f1fc 16% 56%, #f5f6f8 56%);
}
.art-sunset {
  background:
    radial-gradient(circle at 66% 54%, #ffe0a8 0 8%, #ffb45e 8.5% 10%, transparent 10.5%),
    linear-gradient(180deg, #ffd9b0 0%, #f08a4b 42%, #c2521f 62%, #5c2f3c 78%, #2e1a0e 100%);
}
.art-horizon {
  background:
    radial-gradient(circle at 68% 46%, #000 0 9%, #f6e3b4 9.2% 10.5%, transparent 11%),
    radial-gradient(ellipse 46% 20% at 68% 46%, rgb(246 208 138 / 0.8), transparent 70%),
    radial-gradient(circle at 72% 44%, #3a3630 0, #0b0a0e 46%, #050509 100%);
}
.tide-f0 {
  background: linear-gradient(120deg, rgb(120 130 255), rgb(80 210 255) 52%, rgb(190 150 255));
}
.tide-f1 {
  background: linear-gradient(120deg, rgb(255 140 170), rgb(255 190 120) 52%, rgb(200 150 255));
}
.tide-f2 {
  background: linear-gradient(120deg, rgb(60 160 255), rgb(110 220 255) 52%, rgb(160 190 255));
}
.tide-f3 {
  background: linear-gradient(120deg, rgb(240 110 220), rgb(255 150 130) 52%, rgb(140 110 255));
}
.tide-f4 {
  background: linear-gradient(120deg, rgb(60 220 180), rgb(110 230 255) 52%, rgb(170 255 210));
}
.sc-check {
  position: absolute;
  top: 6px;
  right: 6px;
  display: flex;
  align-items: center;
  justify-content: center;
  width: 20px;
  height: 20px;
  border-radius: 50%;
  background: rgb(var(--signal));
  color: rgb(var(--signal-ink));
  box-shadow: 0 1px 4px rgb(0 0 0 / 0.25);
}
.sc-strip {
  display: grid;
  grid-template-columns: repeat(5, minmax(0, 1fr));
  gap: 3px;
}
.sc-strip > * {
  display: block;
  width: 100%;
  height: 22px;
  object-fit: cover;
  border-radius: 2px;
  opacity: 0.5;
}
.sc-strip > .on {
  opacity: 1;
  outline: 1.5px solid rgb(var(--signal));
  outline-offset: -1.5px;
}
.sc-foot {
  display: flex;
  flex-direction: column;
  gap: 4px;
  min-width: 0;
}
.sc-name {
  font-size: 13px;
  font-weight: 600;
  color: rgb(var(--ink));
}
.sc-time {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  font-size: 11px;
  color: rgb(var(--ink-faint));
  white-space: nowrap;
}
.sc-time svg {
  flex-shrink: 0;
}
</style>
