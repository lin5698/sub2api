import { ref, watch } from 'vue'
import type { BalanceErrorCode, BalanceFilter, BalanceItem, BalanceReading } from '@/api/admin/upstreamBalance'

// Only a rate-limited source needs a wake-up. Normal rows never poll a clock.
export function useBalanceRetryAt(item: () => BalanceItem | undefined) {
  const retryAt = ref<string>()
  watch(() => item()?.error_code === 'rate_limited' ? item()?.retry_at : undefined, (value, _, onCleanup) => {
    let timer: ReturnType<typeof setTimeout> | undefined
    const update = () => {
      const delay = value ? Date.parse(value) - Date.now() : 0
      retryAt.value = delay > 0 ? value : undefined
      if (delay > 0) timer = setTimeout(update, Math.min(delay, 2_147_483_647))
    }
    update()
    onCleanup(() => clearTimeout(timer))
  }, { immediate: true, flush: 'sync' })
  return retryAt
}

export function canRefreshBalance(item: BalanceItem): boolean {
  return !!item.template && item.templates.includes(item.template) && item.state !== 'off' &&
    item.state !== 'unsupported' && item.error_code !== 'source_changed'
}

export function balanceKindKey(kind: BalanceReading['kind']): string {
  return 'upstreamBalanceDisplay.kind.' + kind
}

export function balanceStateKey(state: BalanceFilter): string {
  return 'upstreamBalanceDisplay.state.' + state
}

const errorCodes: ReadonlySet<string> = new Set<BalanceErrorCode>([
  'unsupported', 'invalid_source', 'proxy_unavailable', 'unauthorized', 'rate_limited',
  'timeout', 'unavailable', 'invalid_response', 'missing_credentials', 'source_changed'
])

export function balanceErrorKey(code?: string): string {
  return 'upstreamBalanceDisplay.errors.' + (code && errorCodes.has(code) ? code : 'unavailable')
}

function formatValue(value: number, locale: string, minimumFractionDigits: number): string {
  // Keep even tiny positive quotas distinct from an exhausted balance.
  if (value !== 0 && Math.abs(value) < 1e-8) return value.toExponential(2)
  return value.toLocaleString(locale, { minimumFractionDigits, maximumFractionDigits: 8 })
}

export function formatBalanceAmount(value: number | null | undefined, locale: string): string {
  return value != null && Number.isFinite(value) ? formatValue(value, locale, 2) : '—'
}

export function formatBalanceReading(reading: BalanceReading | null | undefined, locale: string): string {
  if (reading?.unlimited) return locale.startsWith('zh') ? '不限量' : 'Unlimited'
  if (reading?.amount == null || !Number.isFinite(reading.amount)) return '—'
  if (reading.unit === '%') return formatValue(reading.amount, locale, 0) + '%'
  if (reading.kind === 'credits') return formatValue(reading.amount, locale, 0)
  return formatBalanceAmount(reading.amount, locale)
}
