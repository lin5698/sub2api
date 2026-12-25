/**
 * 价格面板共用的规则数据加载：渠道列表 + 分组列表 → 审计数据（作用域 + 候选模型）。
 *
 * 渠道占用校验和价格检测都需要完整的渠道目录，不能把第一页当成全部规则。
 */
import { computed, ref } from 'vue'
import { adminAPI } from '@/api/admin'
import type { Channel } from '@/api/admin/channels'
import type { AdminGroup } from '@/types'
import { collectPricingAuditData } from './pricingAudit'
import type { PricingAuditData } from './pricingAudit'

export async function loadPricingChannels(cancelled?: () => boolean): Promise<Channel[]> {
  const result: Channel[] = []
  const seen = new Set<number>()
  let expectedTotal: number | undefined
  for (let page = 1; ; page++) {
    const { items, total } = await adminAPI.channels.list(page, 1000)
    if (cancelled?.()) return []
    if (!Array.isArray(items) || !Number.isSafeInteger(total) || total < 0 ||
        (expectedTotal !== undefined && expectedTotal !== total) || result.length + items.length > total ||
        (!items.length && result.length < total)) {
      throw new Error('Incomplete channel list')
    }
    expectedTotal = total
    for (const channel of items) {
      if (!Number.isSafeInteger(channel.id) || channel.id <= 0 || seen.has(channel.id) || !Array.isArray(channel.group_ids) ||
          !channel.group_ids.every(id => Number.isSafeInteger(id) && id > 0)) throw new Error('Invalid channel bindings')
      seen.add(channel.id)
      result.push(channel)
    }
    if (result.length === total) return result
  }
}

export function usePricingRuleData() {
  const channels = ref<Channel[]>([])
  const groups = ref<AdminGroup[]>([])
  const loading = ref(false)
  const loadFailed = ref(false)

  async function load() {
    if (loading.value) return
    loading.value = true
    loadFailed.value = false
    try {
      const [channelList, groupList] = await Promise.all([
        loadPricingChannels(),
        adminAPI.groups.getAll()
      ])
      channels.value = channelList
      groups.value = groupList
    } catch {
      channels.value = []
      groups.value = []
      loadFailed.value = true
    } finally {
      loading.value = false
    }
  }

  const data = computed<PricingAuditData>(() =>
    collectPricingAuditData(channels.value, groups.value)
  )

  return { channels, groups, loading, loadFailed, data, load }
}
