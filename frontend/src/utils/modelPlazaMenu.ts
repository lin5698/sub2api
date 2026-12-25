import type { CustomMenuItem, PublicSettings } from '@/types'

export const embeddedPlazaPath = '/model-plaza?embedded=1'

/** 仅合并原生入口可见时与其完全等价的旧菜单。菜单标题是站点配置，不随界面语言切换。 */
export function isNativePlazaAlias(
  item: CustomMenuItem | null,
  settings: Partial<PublicSettings> | null,
  viewer: { isAdmin: boolean; isSimpleMode: boolean },
  site: Pick<Location, 'hostname' | 'protocol' | 'port'> = window.location
): boolean {
  if (!item || item.visibility !== 'user' || item.page_slug || !item.url) return false
  if (settings?.model_plaza_enabled !== true || viewer.isSimpleMode || (settings.backend_mode_enabled && !viewer.isAdmin)) return false
  if (!['模型广场', 'Model Plaza'].includes(item.label?.trim())) return false
  if (item.url === '/model-plaza' || item.url === embeddedPlazaPath) return true

  try {
    const url = new URL(item.url)
    if (url.protocol !== site.protocol || url.port !== site.port || url.username || url.password) return false
    if (url.hostname.replace(/^www\./, '') !== site.hostname.replace(/^www\./, '')) return false
    return url.href === url.origin + '/model-plaza' || url.href === url.origin + embeddedPlazaPath
  } catch {
    return false
  }
}
