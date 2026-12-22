<template>
  <div
    class="flex min-h-screen flex-col bg-surface text-ink"
    :class="isClassic ? 'relative isolate' : { 'login-space': login }"
  >
    <ClassicBackdrop v-if="isClassic" />
    <header v-if="isClassic" class="absolute right-4 top-2 z-20 flex items-center gap-2">
      <ScenePicker />
      <LocaleSwitcher />
    </header>
    <header v-else class="auth-width flex items-center justify-between gap-4 py-2">
      <router-link to="/home" class="flex min-w-0 items-center gap-2.5">
        <img :src="siteLogo || '/logo.svg'" alt="" class="h-8 w-8 shrink-0 object-contain" />
        <h1 class="truncate text-xl font-semibold" :class="{ 'text-on-signal': login }">{{ siteName }}</h1>
      </router-link>
      <span v-if="siteSubtitle && !login" class="mr-auto hidden truncate border-l border-rule-strong pl-4 text-sm text-ink-soft md:block">
        {{ siteSubtitle }}
      </span>

      <div class="flex items-center gap-2" :class="{ 'text-on-signal': login }">
        <ScenePicker />
        <div :class="{ 'dark': login }"><LocaleSwitcher /></div>
      </div>
    </header>
    <main class="flex flex-1 items-center" :class="isClassic ? 'relative justify-center px-4 py-16' : 'auth-backdrop py-10'">
      <HomeScene v-if="!isClassic" class="compact" />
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
        <div :class="isClassic ? 'card-glass rounded-2xl p-4 sm:p-8' : 'auth-panel w-full min-w-0 max-w-[28rem] bg-surface'">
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
import HomeScene from '@/components/portal/HomeScene.vue'
import ScenePicker from '@/components/portal/ScenePicker.vue'
import { computed, onMounted } from 'vue'
import { useI18n } from 'vue-i18n'
import LocaleSwitcher from '@/components/common/LocaleSwitcher.vue'
import { useAppStore } from '@/stores'
import { sanitizeUrl } from '@/utils/url'

defineProps<{ login?: boolean }>()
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
.login-space .auth-panel { border-radius: 1.4rem; border: 1px solid #ffffff26; }
.login-space :deep(.title-block-title) { font-family: inherit; font-weight: 650; }
.login-space :deep(.auth-panel .btn-primary) { background: rgb(var(--ink)); color: rgb(var(--surface)); border-color: transparent; }
.login-space :deep(.auth-panel .btn-primary:hover) { opacity: .88; }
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
</style>
