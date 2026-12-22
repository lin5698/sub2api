<template>
  <!-- 后台内嵌形态:已登录,套完整后台布局 -->
  <AppLayout v-if="isEmbedded">
    <ModelPlazaContent :response="data" :loading="loading" :error="loadFailed" @retry="load" embedded />
  </AppLayout>

  <!-- 独立形态:自带导航条(logo/站名 + 登录/回后台) -->
  <div v-else class="min-h-screen bg-[#f5f6f8] dark:bg-paper">
    <PlazaNavBar><ScenePicker /></PlazaNavBar>
    <main class="mx-auto max-w-[1480px] px-4 py-6 sm:px-6 lg:px-10">
      <div v-if="!isClassic" class="relative mb-5 h-28 overflow-hidden rounded-xl">
        <HomeScene class="compact" />
      </div>
      <ModelPlazaContent :response="data" :loading="loading" :error="loadFailed" @retry="load" />
    </main>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute } from 'vue-router'
import HomeScene from '@/components/portal/HomeScene.vue'
import ScenePicker from '@/components/portal/ScenePicker.vue'
import { isClassic } from '@/composables/useInterface'
import AppLayout from '@/components/layout/AppLayout.vue'
import PlazaNavBar from '@/components/modelPlaza/PlazaNavBar.vue'
import ModelPlazaContent from '@/components/modelPlaza/ModelPlazaContent.vue'
import { getModelPlaza, type ModelPlazaResponse } from '@/api/modelPlaza'
import { useAppStore } from '@/stores/app'
import { useAuthStore } from '@/stores/auth'

const route = useRoute()
const { locale } = useI18n()
const appStore = useAppStore()
const authStore = useAuthStore()

const isEmbedded = computed(() => authStore.isAuthenticated && route.query.embedded === '1')

const data = ref<ModelPlazaResponse | null>(null)
const loading = ref(true)
const loadFailed = ref(false)

onMounted(() => {
  // 独立形态导航条需要站点名/Logo;有 __APP_CONFIG__ 注入时同步命中缓存。
  void appStore.fetchPublicSettings()
})

// 接口按当前用户裁剪可见分组、按 Accept-Language 本地化；只接收当前请求的结果。
const viewer = computed(() => authStore.isAuthenticated ? authStore.user?.id : null)
const request = ref(0)
const load = () => request.value++
watch([viewer, locale, request], async (_, __, onCleanup) => {
  const controller = new AbortController()
  onCleanup(() => controller.abort())
  data.value = null
  loading.value = true
  loadFailed.value = false
  try {
    const response = await getModelPlaza({ signal: controller.signal })
    if (!controller.signal.aborted) data.value = response
  } catch {
    if (!controller.signal.aborted) loadFailed.value = true
  } finally {
    if (!controller.signal.aborted) loading.value = false
  }
}, { immediate: true })
</script>

<style scoped>
.plaza-page {
  background: linear-gradient(180deg, rgb(65 132 229 / 7%), transparent 24rem), rgb(var(--paper));
}
</style>
