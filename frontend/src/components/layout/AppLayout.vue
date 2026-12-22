<template>
  <div
    class="min-h-screen bg-paper text-ink"
    :class="isClassic ? 'classic-layout' : ['portal-layout', { 'portal-collapsed': sidebarCollapsed }]"
  >
    <div v-if="isClassic" class="pointer-events-none fixed inset-0 bg-mesh-gradient"></div>
    <SceneArt v-if="!isClassic && !isLake" class="portal-scene-bg" />
    <div v-if="isLake" class="lake-wall" aria-hidden="true">
      <img
        v-for="n in visibleFrames"
        :key="n"
        :src="'/gateway/lake' + (n - 1) + '.webp'"
        alt=""
        class="lake-wall-img"
        :style="{
          opacity: n - 1 === frame.a ? 1 : n - 1 === frame.b ? frame.mix : 0,
          zIndex: n - 1 === frame.a ? 1 : 2
        }"
      />
    </div>
    <AppSidebar v-slot="{ groups, shortcuts, drawerOpen }">
      <div
        class="app-content relative min-h-screen"
        :class="isClassic
          ? ['classic-content transition-all duration-300', sidebarCollapsed ? 'lg:ml-[72px]' : 'lg:ml-64']
          : 'portal-content transition-[margin] duration-200 ease-cut'"
        :inert="drawerOpen || undefined"
      >
        <AppHeader :has-services="groups.length > 0" @search="directoryOpen = true">
          <template v-if="isClassic && $slots.pageMeta" #pageMeta><slot name="pageMeta" /></template>
        </AppHeader>
        <main :class="isClassic
          ? 'p-4 md:p-6 lg:p-8'
          : ['px-3 pt-4 pb-dock sm:px-5 sm:pt-5 lg:px-[25px] lg:py-[22px]', { 'mx-auto max-w-screen-2xl': portal }]">
          <PageSceneBanner v-if="!isClassic">
            <template v-if="$slots.pageMeta" #pageMeta><slot name="pageMeta" /></template>
          </PageSceneBanner>
          <nav v-if="!isClassic && portal && shortcuts.length" class="portal-services card mb-5 p-4 shadow-none" :aria-label="t('nav.quickAccess')">
            <p class="text-xl font-semibold">{{ t('nav.quickAccess') }}</p>
            <div class="mt-3 flex flex-wrap">
              <router-link v-for="item in shortcuts" :key="item.path" :to="{ path: item.path, query: item.query }">
                <component :is="item.icon" class="h-7 w-7" aria-hidden="true" />
                {{ item.label }}
              </router-link>
              <button type="button" aria-haspopup="dialog" @click="directoryOpen = true">
                <Icon name="arrowRight" class="h-7 w-7 text-signal" size="lg" />
                {{ t('nav.allServices') }}
              </button>
            </div>
          </nav>
          <slot />
        </main>
      </div>
      <ServiceDirectory v-if="!isClassic" :show="directoryOpen" :groups="groups" @close="directoryOpen = false" />
    </AppSidebar>
  </div>
</template>

<script setup lang="ts">
import { theme, frame, visibleFrames } from '@/composables/useScene'
import { isClassic } from '@/composables/useInterface'
import SceneArt from '@/components/portal/SceneArt.vue'
import PageSceneBanner from './PageSceneBanner.vue'
import '@/styles/onboarding.css'
import { computed, onMounted, ref } from 'vue'
import { useAppStore } from '@/stores'
import { useAuthStore } from '@/stores/auth'
import { useOnboardingTour } from '@/composables/useOnboardingTour'
import { useOnboardingStore } from '@/stores/onboarding'
import { useI18n } from 'vue-i18n'
import Icon from '@/components/icons/Icon.vue'
import ServiceDirectory from './ServiceDirectory.vue'
import AppSidebar from './AppSidebar.vue'
import AppHeader from './AppHeader.vue'

defineProps<{ portal?: boolean }>()
const { t } = useI18n()
const directoryOpen = ref(false)
const appStore = useAppStore()
const authStore = useAuthStore()
const sidebarCollapsed = computed(() => appStore.sidebarCollapsed)
const isLake = computed(() => !isClassic.value && theme.value === 'lake')
const isAdmin = computed(() => authStore.user?.role === 'admin')

const { replayTour } = useOnboardingTour({
  storageKey: isAdmin.value ? 'admin_guide' : 'user_guide',
  autoStart: true
})

const onboardingStore = useOnboardingStore()

onMounted(() => {
  onboardingStore.setReplayCallback(replayTour)
})

defineExpose({ replayTour })
</script>

<style scoped>
/* 仅在列表是主内容时分配整屏高度。画布下方的任务记录、嵌套列表仍各自滚动。 */
@media (min-width: 1024px) {
  .app-content:has(> main > .table-page-layout:first-child, > main > .scene-sheet-head + .table-page-layout) {
    display: flex;
    flex-direction: column;
    min-height: 100dvh;
  }
  .app-content > main:has(> .table-page-layout:first-child, > .scene-sheet-head + .table-page-layout) {
    display: flex;
    flex: 1 0 auto;
    flex-direction: column;
    padding-block: 16px 12px;
  }
  .app-content > main:has(> .scene-sheet-head + .table-page-layout) > .scene-sheet-head {
    margin-bottom: 12px;
  }
}

.portal-services :is(a, button) {
  @apply flex min-w-0 w-1/3 flex-col items-center gap-2 rounded px-1 py-3 text-center text-[0.8125rem] leading-tight hover:bg-paper-inset hover:text-signal;
  overflow-wrap: anywhere;
  @apply sm:w-1/6 md:w-1/5 xl:w-[10%];
}
.portal-services a :deep(svg) { color: rgb(var(--signal)); }
.portal-services a:nth-child(3n+2) :deep(svg) { @apply text-success-600 dark:text-success-400; }
.portal-services a:nth-child(3n) :deep(svg) { @apply text-warning-600 dark:text-warning-400; }
@media (max-width: 767px) {
  .portal-services a:nth-child(n+6) { display: none; }
}
</style>
