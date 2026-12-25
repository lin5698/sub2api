import { computed, ref, shallowRef, watch, type Ref } from 'vue'
import { getMatrix, type MonitorMatrixRow } from '@/api/channelMonitorV2'
import { getAvailable } from '@/api/groups'
import { getPlazaEstimates, type ModelPlazaGroup, type PlazaComparison } from '@/api/modelPlaza'
import { useAuthStore } from '@/stores/auth'
import { isChannelMonitorV2Mode } from '@/utils/featureFlags'

function emptyComparison(): PlazaComparison {
  return {
    access: 'idle', monitor: 'idle', estimates: 'idle',
    available: new Set<number>(), metrics: new Map(), quotes: new Map()
  }
}

/** 仅详情传入同一平台和模型的分组；关闭或切换身份即丢弃上次查询的所有结果。 */
export function usePlazaComparison(groups: Readonly<Ref<ModelPlazaGroup[]>>) {
  const auth = useAuthStore()
  const viewer = computed(() => auth.isAuthenticated ? auth.user?.id : null)
  const refresh = ref(0)
  const state = shallowRef(emptyComparison())

  watch([groups, viewer, isChannelMonitorV2Mode, refresh], async ([visible, userID, enabled], _, onCleanup) => {
    state.value = emptyComparison()
    const model = visible[0]?.models[0]
    if (!userID || !model?.platform || !model.name) return

    const controller = new AbortController()
    const { signal } = controller
    onCleanup(() => controller.abort())
    function update(patch: Partial<PlazaComparison>) {
      if (!signal.aborted) state.value = { ...state.value, ...patch }
    }

    update({ access: 'loading' })
    let allowed: Set<number>
    try {
      const groups = await getAvailable(signal)
      if (signal.aborted) return
      allowed = new Set(groups.map(group => group.id))
    } catch {
      update({ access: 'error' })
      return
    }

    const eligible = visible.filter(group => allowed.has(group.id))
    const available = new Set(eligible.map(group => group.id))
    update({ access: 'ready', available })
    // 空筛选会请求全部分组；无权限时不发送查询。复合分组按模型的实际平台查询。
    if (!enabled || !available.size) return
    const { platform, name } = model
    const tokenGroups = new Set(eligible.filter(g => g.models[0].pricing?.billing_mode === 'token').map(g => g.id))
    update({ monitor: 'loading', estimates: tokenGroups.size ? 'loading' : 'idle' })

    const filter = { range: '24h' as const, platforms: [platform], groupIds: [...available], models: [name] }
    void getMatrix(filter, 'platform_group_model', false, signal).then(({ items, coverage }) => {
      const metrics = new Map<number, MonitorMatrixRow>()
      for (const row of items) {
        if (row.platform === platform && row.model === name && row.group_id != null && available.has(row.group_id)) {
          metrics.set(row.group_id, row)
        }
      }
      update({ monitor: 'ready', metrics, coverage })
    }).catch(() => update({ monitor: 'error' }))

    if (tokenGroups.size) {
      void getPlazaEstimates(platform, name, [...tokenGroups], signal).then(({ items }) => {
        const quotes = new Map(items.filter(item => tokenGroups.has(item.group_id)).map(item => [item.group_id, item]))
        update({ estimates: 'ready', quotes })
      }).catch(() => update({ estimates: 'error' }))
    }
  }, { immediate: true })

  return { comparison: computed(() => state.value), retry: () => { refresh.value++ } }
}
