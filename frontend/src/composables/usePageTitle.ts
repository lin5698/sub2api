import { computed } from 'vue'
import { useRoute } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { useAppStore, useAuthStore } from '@/stores'
import { useAdminSettingsStore } from '@/stores/adminSettings'
import { resolveRouteMetaKeys } from '@/router/title'
import { resolveSiteBillingMode } from '@/utils/siteBillingMode'

/** 当前路由的页面标题：自定义页取菜单标签，/purchase 随计费模式切换，其余取 meta.titleKey。 */
export function usePageTitle() {
  const route = useRoute()
  const { t } = useI18n()
  const appStore = useAppStore()
  const authStore = useAuthStore()
  const adminSettingsStore = useAdminSettingsStore()

  const routeMetaKeys = computed(() =>
    resolveRouteMetaKeys(route, { billingMode: resolveSiteBillingMode(appStore.cachedPublicSettings) })
  )

  const pageTitle = computed(() => {
    if (route.name === 'CustomPage') {
      const id = route.params.id as string
      const publicItems = appStore.cachedPublicSettings?.custom_menu_items ?? []
      const menuItem = publicItems.find((item) => item.id === id)
        ?? (authStore.isAdmin ? adminSettingsStore.customMenuItems.find((item) => item.id === id) : undefined)
      if (menuItem?.label) return menuItem.label
    }
    const titleKey = routeMetaKeys.value.titleKey
    if (titleKey) return t(titleKey)
    return (route.meta.title as string) || ''
  })

  const pageDescription = computed(() => {
    const key = routeMetaKeys.value.descriptionKey
    return key ? t(key) : (route.meta.description as string) || ''
  })

  return { pageTitle, pageDescription }
}
