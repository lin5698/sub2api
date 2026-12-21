import type { UsageStatsCoverage } from '@/types'

// 严格接口通过 503 details 返回范围。允许分段的快照和趋势直接读取响应中的 usage_coverage。
export const USAGE_STATS_INCOMPLETE_CODE = 'USAGE_STATS_INCOMPLETE'

export interface UsageStatsIncompleteLike {
  status?: number | null
  code?: number | string | null
  reason?: string | null
  details?: UsageStatsCoverage
}

/**
 * 这次失败是不是「统计未就绪」。
 *
 * 优先认 client.ts 收敛出来的 `USAGE_STATS_INCOMPLETE` code；
 * 同时兼容 reason 原文，避免绕过拦截器的调用点（如测试直连）漏判。
 */
export function isUsageStatsIncomplete(err: unknown): boolean {
  if (!err || typeof err !== 'object') return false
  const e = err as UsageStatsIncompleteLike
  if (e.code === USAGE_STATS_INCOMPLETE_CODE) return true
  return e.reason === 'usage_stats_incomplete'
}

export function getUsageCoverage(err: unknown): UsageStatsCoverage | undefined {
  if (isUsageStatsIncomplete(err)) return (err as UsageStatsIncompleteLike).details
}

export function usageTimeFormatter(timeZone?: string) {
  const clock = new Intl.DateTimeFormat('en-US', {
    timeZone, year: 'numeric', month: '2-digit', day: '2-digit',
    hour: '2-digit', minute: '2-digit', second: '2-digit', hourCycle: 'h23', timeZoneName: 'shortOffset'
  })

  return (value: string, elapsedHours = 0): string => {
    const instant = Date.parse(value) + elapsedHours * 3_600_000
    const { year, month, day, hour, minute, second, timeZoneName } = Object.fromEntries(
      clock.formatToParts(instant).map(({ type, value }) => [type, value])
    )
    // RFC3339 fractions may be finer than Date's millisecond precision.
    const fraction = value.match(/[.][0-9]+/)?.[0] ?? ''
    const seconds = second === '00' && !fraction ? '' : ':' + second + fraction
    return `${year}-${month}-${day} ${hour}:${minute}${seconds} ${timeZoneName}`
  }
}
