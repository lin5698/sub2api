<template>
  <AppLayout>
    <div class="space-y-5 text-sm text-ink">
      <header class="flex flex-wrap items-center justify-between gap-3">
        <p class="text-ink-soft">共享审核列表 · 仅手动处置 · 今日统计按北京时间计算</p>
        <button class="btn btn-secondary" :aria-expanded="showSettings" @click="showSettings = !showSettings">{{ showSettings ? '收起设置' : '事件设置与白名单' }}</button>
      </header>
      <CyberSettingsPanel v-if="showSettings" in-center />
      <div v-if="result" class="grid grid-cols-2 gap-3 lg:grid-cols-4">
        <div v-for="(value, label) in metrics" :key="label" class="card p-4">
          <div class="text-xs text-ink-soft">{{ label }}</div>
          <div class="mt-1 text-xl font-semibold tabular-nums">{{ value }}</div>
        </div>
      </div>
      <section class="card space-y-4 p-4">
        <form class="grid gap-3 sm:grid-cols-2 lg:grid-cols-4" @submit.prevent="load(1)">
          <input v-model.trim="filters.q" class="input lg:col-span-2" aria-label="搜索事件" placeholder="事件编号、邮箱、用户 ID、Key 或请求 ID" />
          <select v-model="filters.status" aria-label="审核状态" class="input">
            <option value="">全部审核状态</option>
            <option v-for="(v,k) in states" :key="k" :value="k">{{ v }}</option>
          </select>
          <select v-model="filters.restriction" aria-label="暂停状态" class="input">
            <option value="">全部暂停状态</option>
            <option v-for="(v,k) in restrictions" :key="k" :value="k">{{ v }}</option>
          </select>
          <input v-model.trim="filters.model" class="input" aria-label="模型" placeholder="模型" />
          <div class="flex gap-2">
            <input v-model.trim="filters.group" class="input min-w-0" aria-label="分组 ID" placeholder="分组 ID" />
            <input v-model.trim="filters.channel" class="input min-w-0" aria-label="渠道 ID" placeholder="渠道 ID" />
          </div>
          <label class="flex items-center gap-2">从<input v-model="from" type="datetime-local" class="input min-w-0" /></label>
          <label class="flex items-center gap-2">至<input v-model="until" type="datetime-local" class="input min-w-0" /></label>
          <label class="flex items-center gap-2"><input v-model="filters.repeat" type="checkbox" />仅重复触发用户</label>
          <button class="btn btn-primary" :disabled="loading">{{ loading ? '查询中…' : '查询 / 刷新' }}</button>
        </form>
        <p v-if="error" class="text-danger-600" role="alert">{{ error }}</p>
        <div v-else-if="result" class="overflow-x-auto">
          <table class="w-full whitespace-nowrap text-left text-sm">
            <thead class="text-xs text-ink-soft"><tr><th>事件 / 触发时间</th><th>用户 / Key</th><th>模型</th><th>暂停状态</th><th>审核 / 证据</th><th>操作</th></tr></thead>
            <tbody>
              <tr v-for="item in result.items" :key="item.id" class="border-t border-gray-100 dark:border-dark-700">
                <td>CY-{{ item.id }}<small>{{ displayTime(item.created_at) }}</small></td>
                <td>{{ item.email }} #{{ item.user_id }}<small>{{ item.metadata.key_name }} {{ item.metadata.key_mask }} · #{{ item.key_id }}</small></td>
                <td>{{ item.metadata.model }}</td>
                <td>{{ restriction(item) }}<small v-if="item.suspended_until && item.restriction === 'active'">至 {{ displayTime(item.suspended_until) }}</small></td>
                <td><span :class="{'text-amber-700 dark:text-amber-300': item.status === 'pending'}">{{ states[item.status] }} {{ item.amount }}</span><small>{{ proofs[item.evidence_state] }}</small></td>
                <td><button class="btn btn-secondary btn-sm" @click="selected = item.id">详情</button></td>
              </tr>
            </tbody>
          </table>
          <p v-if="!result.items.length" class="py-10 text-center text-ink-soft">暂无匹配的安全事件</p>
          <div class="mt-3 flex items-center justify-end gap-3">
            共 {{ result.total }} 件 · 第 {{ page }} 页
            <button class="btn btn-secondary btn-sm" :disabled="loading || page === 1" @click="load(page-1)">上一页</button>
            <button class="btn btn-secondary btn-sm" :disabled="loading || page*20 >= result.total" @click="load(page+1)">下一页</button>
          </div>
        </div>
      </section>
      <CyberEventReview v-if="selected" :id="selected" :restriction="restriction" @close="selected = undefined" @changed="load(page)" />
    </div>
  </AppLayout>
</template>
<script setup lang="ts">
import { computed, onMounted, onUnmounted, reactive, ref } from 'vue'
import AppLayout from '@/components/layout/AppLayout.vue'
import CyberSettingsPanel from './settings/CyberSettingsPanel.vue'
import CyberEventReview from './CyberEventReview.vue'
import { cyberAPI, states, restrictions, proofs, type CyberList, type CyberEvent } from '@/api/admin/cyberEvents'

const filters = reactive({ q: '', status: '', restriction: '', model: '', group: '', channel: '', repeat: false })
const from = ref('')
const until = ref('')
const result = ref<CyberList>()
const showSettings = ref(false)
const selected = ref<number>()
const loading = ref(false)
const error = ref('')
const page = ref(1)
const now = ref(Date.now())
const displayTime = (date: string) => new Date(date).toLocaleString()
const metrics = computed(() => {
  const stats = result.value?.stats
  return stats && { '今日触发 / 用户': `${stats.hits} / ${stats.people}`, '待人工审核': stats.pending, '暂停中的 Key': stats.paused, '今日扣款 · Credit': stats.charged }
})
function restriction(e: CyberEvent) {
  if (e.restriction !== 'active' || !e.suspended_until) return restrictions[e.restriction]
  const mins = Math.ceil((Date.parse(e.suspended_until) - now.value) / 60000)
  return mins > 0 ? `暂停中 · 剩余 ${mins} 分钟` : restrictions.expired
}
let query = 0
async function load(target: number) {
  const seq = ++query
  loading.value = true
  error.value = ''
  try {
    const data = await cyberAPI.list({ ...filters, page: target, page_size: 20,
      from: from.value ? new Date(from.value).toISOString() : undefined,
      until: until.value ? new Date(until.value).toISOString() : undefined })
    if (seq === query) {
      page.value = target
      result.value = data
      now.value = Date.now()
    }
  } catch (e) {
    if (seq === query) error.value = `查询失败：${(e as Error).message}`
  } finally {
    if (seq === query) loading.value = false
  }
}
let timer: ReturnType<typeof setInterval>
onMounted(() => {
  void load(1)
  timer = setInterval(() => { now.value = Date.now() }, 60000)
})
onUnmounted(() => clearInterval(timer))
</script>
<style scoped>
th, td { padding: .75rem .6rem; }
small { display: block; margin-top: .25rem; opacity: .75; }
</style>
