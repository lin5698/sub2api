<template>
  <BaseDialog :show="visible" :title="t('localCaptcha.title')" width="narrow" :z-index="90" @close="reset">
    <div class="captcha" data-testid="local-captcha">
      <div
        v-if="mode !== 'assist'"
        ref="tabs"
        role="tablist"
        :aria-label="t('localCaptcha.methods')"
        class="-mt-2 grid grid-cols-3 border-b border-rule"
        @keydown="navigateTabs"
      >
        <button
          v-for="(item, key) in methods"
          :id="uid + key"
          :key="key"
          type="button"
          role="tab"
          :aria-selected="mode === key"
          :aria-controls="uid + 'panel'"
          :tabindex="mode === key ? 0 : -1"
          class="captcha-tab"
          @click="mode !== key && load(key)"
        >
          <svg class="size-[18px] shrink-0" viewBox="0 0 24 24" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round" fill="none" aria-hidden="true">
            <path :d="item" />
          </svg>
          {{ t('localCaptcha.' + key) }}
        </button>
      </div>
      <section
        :id="uid + 'panel'"
        :role="mode === 'assist' ? undefined : 'tabpanel'"
        :aria-labelledby="mode === 'assist' ? undefined : uid + mode"
      >
        <div v-if="phase === 'loading'" role="status" class="flex min-h-48 items-center justify-center gap-2 text-sm text-ink-soft">
          <Icon name="refresh" size="sm" class="motion-safe:animate-spin" aria-hidden="true" />
          {{ t('localCaptcha.loading') }}
        </div>
        <div v-else-if="phase === 'error'" class="flex flex-col items-center gap-4 py-9 text-center">
          <Icon name="exclamationCircle" size="xl" class="text-ink-faint" aria-hidden="true" />
          <p role="alert" class="text-sm text-ink">{{ t('localCaptcha.' + issue) }}</p>
          <button type="button" class="btn btn-secondary" @click="load(mode)">
            {{ t(mode === 'assist' ? 'localCaptcha.manual' : 'localCaptcha.retry') }}
          </button>
        </div>
        <template v-else>
          <p v-if="issue" role="alert" class="mt-3 text-sm text-status-danger">{{ t('localCaptcha.' + issue) }}</p>
          <div v-if="reviewID" class="space-y-4 pb-4 pt-2 text-sm">
            <h4 role="status" class="flex items-center gap-2 text-base font-semibold text-ink">
              <Icon name="clock" class="text-signal" aria-hidden="true" />{{ t('localCaptcha.reviewTitle') }}
            </h4>
            <p class="leading-relaxed text-ink-soft">{{ t('localCaptcha.reviewHint') }}</p>
            <div class="rounded-md border border-rule bg-paper-inset p-3">
              <p class="text-xs text-ink-faint">{{ t('localCaptcha.reviewCode') }}</p>
              <code
                class="mt-1 block select-all break-all font-mono font-semibold text-ink" dir="ltr"
                tabindex="0" @focus="selectReviewID"
              >{{ reviewID }}</code>
            </div>
            <button type="button" class="btn btn-primary min-h-11 w-full" :disabled="checking" @click="checkReview">
              {{ t(checking ? 'localCaptcha.checking' : 'localCaptcha.check') }}
            </button>
          </div>
          <LocalCaptchaPuzzle
            v-else-if="puzzle"
            :key="puzzle.id"
            :puzzle="puzzle"
            :busy="phase === 'submitting'"
            @submit="submit"
            @refresh="load(mode)"
            @image-error="fail('imageError')"
          />
        </template>
      </section>
      <div class="flex items-center justify-between gap-2 border-t border-rule pt-1.5">
        <button
          type="button"
          class="flex min-h-10 items-center gap-1.5 text-sm font-medium text-signal hover:underline"
          @click="load(mode === 'assist' ? 'slide' : 'assist')"
        >
          <Icon :name="mode === 'assist' ? 'arrowLeft' : 'userCircle'" size="sm" aria-hidden="true" />
          {{ t(mode === 'assist' ? 'localCaptcha.back' : 'localCaptcha.manual') }}
        </button>
        <span v-if="seconds" role="timer" class="flex shrink-0 items-center gap-1 text-xs tabular-nums text-ink-faint" :class="{ 'text-status-danger': seconds <= 10 }">
          <Icon name="clock" size="sm" aria-hidden="true" />{{ t('localCaptcha.remaining', { time: remaining }) }}
        </span>
      </div>
      <p v-if="mode !== 'assist'" class="text-xs leading-relaxed text-ink-faint">{{ t('localCaptcha.privacy') }}</p>
    </div>
  </BaseDialog>
</template>

<script setup lang="ts">
import { nextTick, ref, useId } from 'vue'
import { useI18n } from 'vue-i18n'
import BaseDialog from '@/components/common/BaseDialog.vue'
import Icon from '@/components/icons/Icon.vue'
import LocalCaptchaPuzzle from './LocalCaptchaPuzzle.vue'
import { useLocalCaptcha } from './useLocalCaptcha'

const { t } = useI18n()
const {
  visible, mode, phase, issue, puzzle, reviewID, checking, seconds, remaining,
  verify, reset, load, fail, submit, checkReview
} = useLocalCaptcha()
const uid = useId()
const tabs = ref<HTMLElement>()
const methods = {
  slide: 'M4 13V6h6a2.5 2.5 0 1 1 4 0h5v5a2.5 2.5 0 1 1 0 4v5h-6a2.5 2.5 0 1 0-4 0H4v-3a2.5 2.5 0 1 0 0-4Z',
  click: 'M9 9 20 13l-4 2 4 4-2 2-4-4-2 4Z M5 10H2m3-5L3 3m7 2V2m4 4 2-2M6 14l-2 2',
  rotate: 'M4 11a8 8 0 1 1 2.2 6.5M4 5v6h6 M12 9v3l2 2'
}

async function selectReviewID(event: FocusEvent) {
  const code = event.currentTarget as HTMLElement
  await nextTick()
  if (document.activeElement === code) document.getSelection()?.selectAllChildren(code)
}

// Move focus independently. Only activating a tab should consume a new challenge.
function navigateTabs(event: KeyboardEvent) {
  const buttons = Array.from(tabs.value?.querySelectorAll('button') ?? [])
  const current = buttons.indexOf(event.target as HTMLButtonElement)
  if (current < 0) return
  const destination: Record<string, number> = {
    ArrowRight: (current + 1) % buttons.length,
    ArrowLeft: (current + buttons.length - 1) % buttons.length,
    Home: 0,
    End: buttons.length - 1
  }
  if (!(event.key in destination)) return
  event.preventDefault()
  buttons[destination[event.key]].focus()
}

defineExpose({ verify, reset })
</script>

<style scoped>
.captcha {
  container-type: inline-size;
  padding-bottom: env(safe-area-inset-bottom, 0px);
}
.captcha-tab {
  @apply relative flex min-h-11 items-center justify-center gap-1.5 px-1 text-sm font-medium text-ink-soft hover:text-signal;
}
.captcha-tab[aria-selected="true"] {
  @apply font-semibold text-signal;
}
.captcha-tab[aria-selected="true"]::after {
  content: '';
  position: absolute;
  inset: auto 9% -1px;
  height: 3px;
  border-radius: 2px;
  background: currentColor;
}
@container (max-width: 339px) {
  .captcha-tab { font-size: 13px; }
  .captcha-tab svg { display: none; }
}
</style>
