import type { UsageCoverageSegment } from '@/types'
import { formatDateLocalInput } from '@/utils/format'

// Admin exact-time APIs cap a request at 168 hours. Conversion to inclusive
// calendar dates is valid only when both endpoints are local day boundaries.
function isLocalDayStart(value: string) {
  const date = new Date(value)
  return !/\.\d*[1-9]/.test(value) && date.getTime() === date.setHours(0, 0, 0, 0)
}

function fitsExactRange(start: string, end: string) {
  const width = Date.parse(end) - Date.parse(start)
  const limit = 168 * 3_600_000
  if (width !== limit) return width < limit
  // Date.parse drops the sub-millisecond precision retained by the API.
  const remainder = (time: string) => (time.match(/\.(\d+)/)?.[1] ?? '').padEnd(9, '0').slice(3)
  return remainder(end) <= remainder(start)
}

export function canSelectSegment({ start_time, end_time }: UsageCoverageSegment) {
  return fitsExactRange(start_time, end_time) || (isLocalDayStart(start_time) && isLocalDayStart(end_time))
}

export function coveredRange({ start_time, end_time }: UsageCoverageSegment) {
  const start = Date.parse(start_time)
  const end = Date.parse(end_time)
  const granularity: 'hour' | 'day' = end - start <= 24 * 3_600_000 ? 'hour' : 'day'
  return {
    startDate: formatDateLocalInput(new Date(start)),
    endDate: formatDateLocalInput(new Date(isLocalDayStart(end_time) ? end - 1 : end)),
    exactRange: fitsExactRange(start_time, end_time) ? { start_time, end_time } : undefined,
    granularity,
  }
}
