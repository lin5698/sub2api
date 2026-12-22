import { computed, ref, watch, toValue, type MaybeRefOrGetter } from 'vue'
import { useAppStore, useAuthStore } from '@/stores'
import { getModelPlaza, type ModelPlazaGroup } from '@/api/modelPlaza'
import { FeatureFlags, isFeatureFlagEnabled } from '@/utils/featureFlags'

export function usePortalModels(active: MaybeRefOrGetter<boolean> = true) {
  const app = useAppStore()
  const auth = useAuthStore()
  const enabled = computed(
    () =>
      toValue(active) &&
      isFeatureFlagEnabled(FeatureFlags.modelPlaza) &&
      (auth.isAuthenticated || !app.cachedPublicSettings?.model_plaza_require_auth)
  )
  const groups = ref<ModelPlazaGroup[]>([])
  const failed = ref(false)
  const loading = ref(false)
  watch(
    [enabled, () => auth.user?.id],
    async ([visible], _, cleanup) => {
      groups.value = []
      failed.value = false
      loading.value = visible
      if (!visible) return
      const controller = new AbortController()
      cleanup(() => controller.abort())
      try {
        const data = await getModelPlaza({ signal: controller.signal })
        if (!controller.signal.aborted) groups.value = data.groups
      } catch {
        if (!controller.signal.aborted) failed.value = true
      } finally {
        if (!controller.signal.aborted) loading.value = false
      }
    },
    { immediate: true }
  )
  const models = computed(() =>
    groups.value.flatMap((group) => group.models.filter((m) => m.pricing).map((model) => ({ group, model })))
  )
  return { enabled, models, failed, loading }
}
