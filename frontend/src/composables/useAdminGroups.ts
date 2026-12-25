import { ref, shallowRef } from 'vue'
import type { AdminGroup } from '@/types'

export type GroupLoadState = 'loading' | 'error' | undefined

// Keep each selector's scope local. A previous dialog/user may finish loading later.
export function useAdminGroups(fetchGroups: () => Promise<AdminGroup[]>) {
  const groups = shallowRef<AdminGroup[]>([])
  const state = ref<GroupLoadState>('loading')
  let version = 0

  async function load() {
    const request = ++version
    state.value = 'loading'
    groups.value = []
    try {
      const rows = await fetchGroups()
      if (request !== version) return
      groups.value = rows
      state.value = undefined
    } catch (error) {
      if (request !== version) return
      state.value = 'error'
      console.error('Failed to load groups:', error)
    }
  }

  return { groups, state, load }
}
