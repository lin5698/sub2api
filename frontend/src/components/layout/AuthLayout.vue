<template>
  <div
    class="flex min-h-screen flex-col bg-surface text-ink"
    :class="isClassic ? 'relative isolate' : { 'login-space': login, 'login-themed': themedLogin }"
  >
    <ClassicBackdrop v-if="isClassic" />
    <SceneArt v-else-if="themedLogin" class="login-art" />
    <header v-if="isClassic" class="absolute right-4 top-2 z-20 flex items-center gap-2">
      <ScenePicker />
      <LocaleSwitcher />
    </header>
    <header v-else class="auth-width flex items-center justify-between gap-4 py-2">
      <router-link to="/home" class="flex min-w-0 items-center gap-2.5">
        <img :src="siteLogo || '/logo.svg'" alt="" class="h-8 w-8 shrink-0 object-contain" />
        <h1 class="truncate text-xl font-semibold" :class="{ 'text-on-signal': login && !themedLogin }">{{ siteName }}</h1>
      </router-link>
      <span v-if="siteSubtitle && !login" class="mr-auto hidden truncate border-l border-rule-strong pl-4 text-sm text-ink-soft md:block">
        {{ siteSubtitle }}
      </span>

      <div class="flex items-center gap-2" :class="{ 'text-on-signal': login && !themedLogin }">
        <ScenePicker />
        <div :class="{ dark: login && !themedLogin }"><LocaleSwitcher /></div>
      </div>
    </header>
    <main class="flex flex-1 items-center" :class="isClassic ? 'relative justify-center px-4 py-16' : 'auth-backdrop py-10'">
      <HomeScene v-if="!isClassic && !themedLogin" class="compact" />
      <div :class="isClassic ? 'w-full min-w-0 max-w-md' : ['auth-width flex justify-center lg:justify-end', { 'login-grid': login }]">
        <div v-if="isClassic && appStore.publicSettingsLoaded" class="mb-8 text-center [overflow-wrap:anywhere]">
          <router-link to="/home" class="mb-4 inline-flex h-16 w-16 overflow-hidden rounded-2xl shadow-lg shadow-primary-500/30">
            <img :src="siteLogo || '/logo.svg'" :alt="siteName" class="h-full w-full object-contain" />
          </router-link>
          <h1 class="mb-2 bg-gradient-to-r from-primary-600 to-primary-500 bg-clip-text text-3xl font-bold text-transparent">{{ siteName }}</h1>
          <p class="text-sm text-gray-500 dark:text-dark-400">{{ siteSubtitle || t('admin.settings.site.siteSubtitlePlaceholder') }}</p>
        </div>
        <section v-if="!isClassic && login" class="login-intro">
          <h2>{{ t('auth.orbitTitle') }}</h2>
          <p>{{ t('auth.orbitSummary') }}</p>
          <nav class="orbit-links">
            <router-link v-if="showPlaza" to="/model-plaza">{{ t('nav.modelPlaza') }} <span aria-hidden="true">↗</span></router-link>
            <router-link to="/key-usage">{{ t('keyUsage.title') }} <span aria-hidden="true">→</span></router-link>
          </nav>
        </section>
        <div :class="isClassic ? 'card-glass rounded-2xl p-4 sm:p-8' : ['auth-panel w-full min-w-0 max-w-[28rem]', themedLogin ? 'card' : 'bg-surface']">
          <slot />
          <div v-if="!isClassic && $slots.footer" class="mt-5 text-center text-sm text-ink-soft">
            <slot name="footer" />
          </div>
        </div>
        <div v-if="isClassic && $slots.footer" class="mt-6 text-center text-sm">
          <slot name="footer" />
        </div>
        <footer v-if="isClassic" class="mt-8 text-center text-xs text-gray-400 [overflow-wrap:anywhere] dark:text-dark-500">
          &copy; {{ currentYear }} {{ siteName }}. {{ t('home.footer.allRightsReserved') }}
        </footer>
      </div>
    </main>
    <footer v-if="!isClassic" class="auth-width py-4 text-xs text-ink-soft [overflow-wrap:anywhere]">
      &copy; {{ currentYear }} {{ siteName }}
    </footer>
  </div>
</template>

<script setup lang="ts">
import ClassicBackdrop from '@/components/portal/ClassicBackdrop.vue'
import { isClassic } from '@/composables/useInterface'
import { theme } from '@/composables/useScene'
import SceneArt from '@/components/portal/SceneArt.vue'
import HomeScene from '@/components/portal/HomeScene.vue'
import ScenePicker from '@/components/portal/ScenePicker.vue'
import { computed, onMounted } from 'vue'
import { useI18n } from 'vue-i18n'
import LocaleSwitcher from '@/components/common/LocaleSwitcher.vue'
import { useAppStore } from '@/stores'
import { sanitizeUrl } from '@/utils/url'

const props = defineProps<{ login?: boolean }>()
const themedLogin = computed(() => props.login && !isClassic.value && theme.value !== 'lake')
const { t } = useI18n()
const appStore = useAppStore()
const showPlaza = computed(() => {
  const settings = appStore.cachedPublicSettings
  return settings?.model_plaza_enabled && !settings.model_plaza_require_auth && !settings.backend_mode_enabled
})
const siteName = computed(() => appStore.siteName || 'Sub2API')
const siteLogo = computed(() => sanitizeUrl(appStore.siteLogo || '', { allowRelative: true, allowDataUrl: true }))
const siteSubtitle = computed(() => appStore.cachedPublicSettings?.site_subtitle)
const currentYear = new Date().getFullYear()

onMounted(() => {
  appStore.fetchPublicSettings()
})
</script>

<style scoped>
.card-glass :deep(.title-block-title), .card-glass :deep(.title-block-title + p) {
  text-align: center;
}

.auth-backdrop > .auth-width { position: relative; z-index: 1; }

.auth-width {
  width: min(90%, 84rem);
  margin-inline: auto;
}
.auth-backdrop {
  position: relative;
  isolation: isolate;
  background-color: rgb(var(--gateway-navy));
}
.auth-panel {
  padding: clamp(1.25rem, 4vw, 2.5rem);
  border-radius: var(--gateway-card);
  box-shadow: var(--gateway-shadow);
}
.auth-panel :deep(.input), .auth-panel :deep(.btn-primary) {
  min-height: var(--touch-min);
  border-radius: var(--gateway-button);
}
.auth-panel :deep(.input:not(:disabled)) { background-color: rgb(var(--surface)); }
.login-space { background: rgb(var(--gateway-navy)); }
.login-space header { padding-block: 1.1rem; border-bottom: 1px solid #ffffff20; }
.login-space footer { color: #a7afbb; }
.login-space .auth-backdrop { padding-block: 2rem; }
.login-grid { display: grid; grid-template-columns: minmax(0, 1fr) minmax(23rem, 27rem); gap: 5%; align-items: center; }
.login-intro {
  min-width: 0;
  padding-top: 1rem;
  color: white;
}
.orbit-links { display: flex; gap: .75rem; flex-wrap: wrap; margin-top: 1.5rem; }
.orbit-links a { display: inline-flex; gap: 1.2rem; align-items: center; color: white; border: 1px solid #ffffff66; background: #000b; border-radius: .55rem; padding: .75rem 1.1rem; font-weight: 500; font-size: .9rem; }
.orbit-links a:first-child { color: #090b10; background: white; }
.orbit-links a:hover { text-decoration: underline; text-underline-offset: .25rem; }
.orbit-links a:focus-visible { outline: 2px solid #9ec8ff; outline-offset: 3px; }
.login-intro h2 { color: white; font: 600 clamp(2.4rem, 4vw, 4.25rem)/1.15 system-ui, sans-serif; letter-spacing: -.04em; white-space: pre-line; }
.login-intro p { margin-top: 1rem; max-width: 31rem; line-height: 1.7; text-wrap: pretty; }
.login-space:not(.login-themed) .auth-panel { border-radius: 1.4rem; border: 1px solid #ffffff26; }
.login-space :deep(.title-block-title) { font-family: inherit; font-weight: 650; }
.login-space:not(.login-themed) :deep(.auth-panel .btn-primary) { background: rgb(var(--ink)); color: rgb(var(--surface)); border-color: transparent; }
.login-space:not(.login-themed) :deep(.auth-panel .btn-primary:hover) { opacity: .88; }
@media (max-width: 900px) {
  .login-grid { grid-template-columns: minmax(0, 28rem); gap: 1rem; }
  .login-space .auth-backdrop { padding-block: 1rem; }
  .login-space header { padding-block: .55rem; gap: .75rem; }
  .login-intro { padding: .75rem 0; }
  .orbit-links { gap: .5rem; margin-top: 1rem; }
  .orbit-links a { padding: .65rem .8rem; gap: .55rem; font-size: .8rem; }
  .login-intro h2 { font-size: clamp(1.35rem, 5vw, 1.85rem); }
  .login-intro p { display: none; }
}

/* The login scene spans the header and footer. The shared compact banner still
   supplies the photo treatment for Lake Tahoe and the other auth pages. */
.login-themed {
  position: relative;
  isolation: isolate;
  min-height: 100svh;
  background: rgb(var(--paper));
}
.login-themed > .login-art { z-index: -1; }
.login-themed .login-art::after {
  content: '';
  position: absolute;
  inset: 0;
  background: linear-gradient(180deg, rgb(var(--paper) / .64), transparent 7rem,
    transparent calc(100% - 6rem), rgb(var(--paper) / .94));
}
.login-themed .auth-backdrop { background: transparent; }
.login-themed > header { border-color: rgb(var(--rule) / .75); }
.login-themed > footer { color: rgb(var(--ink-soft)); }
.login-themed .login-intro { color: rgb(var(--ink)); }
.login-themed .login-intro h2 {
  color: inherit;
  font-family: var(--font-display);
  line-height: 1.22;
  letter-spacing: -.025em;
  text-wrap: balance;
}
.login-themed .login-intro p { max-width: min(31rem, 39vw); }
.login-themed .orbit-links a {
  color: rgb(var(--ink));
  border-color: var(--btn-border);
  background: rgb(var(--surface) / .9);
  border-radius: var(--btn-radius);
}
.login-themed .orbit-links a:first-child {
  color: rgb(var(--signal-ink));
  border-color: transparent;
  background: rgb(var(--signal));
}
.login-themed .orbit-links a:focus-visible { outline-color: rgb(var(--signal)); }
.login-themed .auth-panel {
  box-shadow: var(--card-shadow), 0 24px 80px -44px rgb(var(--signal) / .35);
}
/* 渐变背景切换时，文字需在同一帧换色，避免浅底上短暂保留浅色字。 */
.login-themed .auth-panel :deep(.btn-primary) {
  transition-property: filter, box-shadow, transform, opacity;
}
.login-themed :deep(.title-block-title) { font-family: var(--font-display); }
.login-themed .auth-panel :deep(.input) { border-radius: var(--btn-radius); }
.login-themed .auth-panel :deep(.input:focus) { border-color: rgb(var(--signal)); }

/* Place the main artwork in the gap between the copy and the sign-in form. */
.login-themed .login-art :deep(.bg-blue) {
  background:
    radial-gradient(ellipse 75% 105% at 91% -8%, transparent 68%, rgb(var(--signal) / .13) 68.2%, transparent 87%),
    radial-gradient(ellipse 82% 120% at 105% -5%, rgb(var(--signal) / .23), rgb(var(--signal) / .04) 70%, transparent 70.2%),
    linear-gradient(150deg, rgb(var(--signal) / .11), transparent 55%);
}
.login-themed .login-art :deep(.bg-sunset) {
  background: linear-gradient(180deg, transparent 10%, rgb(249 136 74 / .16) 72%, rgb(198 88 64 / .3));
}
.login-themed .login-art :deep(.bg-sunset .sun) {
  width: min(19vw, 30vh, 18rem);
  height: auto;
  aspect-ratio: 1;
  left: 51%;
  top: 41%;
  transform: translate(-50%, -50%);
  background: linear-gradient(155deg, #ffdb95, #ff895c 70%, #ef7754);
  box-shadow: 0 0 7rem 2rem rgb(255 139 66 / .32);
}
.login-themed .login-art :deep(.bg-sunset .m1) { width: 100%; height: 52%; }
.login-themed .login-art :deep(.bg-sunset .m2) { width: 90%; height: 40%; }
.login-themed .login-art :deep(.bg-sunset .m3) { width: 80%; height: 29%; }
.login-themed .login-art :deep(.bg-sunset .m4) { width: 80%; height: 25%; }
.login-themed .login-art :deep(.bg-horizon .stars) { opacity: .24; }
.login-themed .login-art :deep(.bg-horizon .hole) {
  width: min(54vw, 75vh, 54rem);
  height: auto;
  top: 29%;
  left: 51%;
  transform: translate(-50%, -50%);
}
.login-themed .login-art :deep(.bg-tide) {
  mask-image: linear-gradient(100deg, #0005 8%, #0008 33%, #000 65%);
}
@media (min-width: 901px) and (max-width: 1280px) {
  .login-themed .login-art :deep(.bg-horizon .hole),
  .login-themed .login-art :deep(.bg-sunset .sun) { left: 40%; top: 22%; }
  .login-themed .login-art :deep(.bg-horizon .hole) { width: min(39vw, 48vh); }
  .login-themed .login-art :deep(.bg-sunset .sun) { width: min(13vw, 17vh); }
}
@media (max-width: 900px) {
  .login-themed .login-art :deep(.bg-horizon .hole),
  .login-themed .login-art :deep(.bg-sunset .sun) { left: 78%; top: 8.5rem; }
  .login-themed .login-art :deep(.bg-horizon .hole) { width: min(64vw, 20rem); }
  .login-themed .login-art :deep(.bg-sunset .sun) { width: min(23vw, 7rem); }
  .login-themed .login-art :deep(.bg-tide) { opacity: .7; }
}
</style>
