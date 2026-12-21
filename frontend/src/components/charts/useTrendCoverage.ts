import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { Plugin } from 'chart.js'
import { useChartTheme } from '@/features/chart-theme/useChartTheme'
import { withAlpha } from '@/styles/chartPalette'
import type { TrendDataPoint, UsageCoverageSegment, UsageStatsCoverage } from '@/types'

interface TrendSlot {
  label: string
  point: TrendDataPoint | null
  excluded: boolean
}

const HOUR = 3600000
const DAY = 24 * HOUR

// Encode the local clock as UTC fields, independent of the browser's timezone.
function wallClock(local: Intl.DateTimeFormat, time: number) {
  const fields = Object.fromEntries(local.formatToParts(time).map(part => [part.type, Number(part.value)]))
  return Date.UTC(fields.year, fields.month - 1, fields.day, fields.hour, fields.minute, fields.second, time % 1000)
}

function bucketLabels(segment: UsageCoverageSegment, local: Intl.DateTimeFormat, hourly: boolean) {
  const start = Date.parse(segment.start_time)
  // Date.parse truncates RFC3339 sub-milliseconds. Round the exclusive end
  // upward so the last bucket survives even when it contains only microseconds.
  const end = Date.parse(segment.end_time) + Number(/\.\d{3}\d*[1-9]/.test(segment.end_time))
  // SQL groups by label within each covered segment, even when a rollback
  // ends inside an hour and its remaining minutes share an earlier label.
  const labels = new Set<string>()
  if (hourly) {
    // Move to each next local hour, including the clipped edges of a rolling window.
    for (let cursor = start; cursor < end;) {
      const clock = wallClock(local, cursor)
      // Match dashboardTrendBucket even when the first occurrence preceded
      // the window. Verify the same wall time under the previous day's offset.
      const earlier = cursor - DAY + clock - wallClock(local, cursor - DAY)
      const repeated = earlier < cursor && wallClock(local, earlier) === clock
      labels.add(new Date(clock).toISOString().slice(0, 13).replace('T', ' ') + (repeated ? ':00 (2)' : ':00'))
      // Both the offset transition and the end of a repeated interval can
      // split an hour (e.g. Chatham at :45). Find the first changed instant.
      let next = Math.min(end, cursor + HOUR - clock % HOUR)
      const sameBucket = (time: number) => {
        const elapsed = time - cursor
        return wallClock(local, time) === clock + elapsed &&
          (!repeated || wallClock(local, earlier + elapsed) === clock + elapsed)
      }
      if (!sameBucket(next - 1)) {
        let before = cursor
        while (next - before > 1) {
          const mid = Math.floor((before + next) / 2)
          if (sameBucket(mid)) before = mid
          else next = mid
        }
      }
      cursor = next
    }
  } else {
    // Iterate calendar labels, not elapsed 24-hour durations across DST.
    const first = Math.floor(wallClock(local, start) / DAY) * DAY
    const last = wallClock(local, end - 1)
    for (let day = first; day <= last; day += DAY) {
      labels.add(new Date(day).toISOString().slice(0, 10))
    }
  }
  return labels
}

// Strict queries omit unverified intervals. Local queries include their records
// in full-window buckets, with zero usage wherever no local record was found.
export function useTrendCoverage(
  trend: () => TrendDataPoint[],
  coverage: () => UsageStatsCoverage | undefined,
  granularity: () => 'hour' | 'day' | undefined,
) {
  const { t } = useI18n()
  const { palette } = useChartTheme()
  const partial = computed(() => Boolean(coverage()?.excluded.length))
  const localBasis = computed(() => coverage()?.basis === 'local')
  const slots = computed<TrendSlot[]>(() => {
    const range = coverage()
    if (!range || (!localBasis.value && !range.excluded.length)) {
      return trend().map(point => ({ label: point.date, point, excluded: false }))
    }
    const hourly = granularity() === 'hour'
    const local = new Intl.DateTimeFormat('en', {
      timeZone: range.timezone, year: 'numeric', month: '2-digit', day: '2-digit',
      hour: '2-digit', minute: '2-digit', second: '2-digit', hourCycle: 'h23',
    })
    if (localBasis.value) {
      const points = new Map(trend().map(point => [point.date, point]))
      const buckets = new Map<string, TrendSlot>()
      // A verification boundary can split one SQL bucket. Keep its single
      // full-window value and shade it if any part is unverified.
      for (const segment of range.segments) {
        for (const label of bucketLabels(segment, local, hourly)) {
          const excluded = Boolean(segment.reason_code || buckets.get(label)?.excluded)
          const point = points.get(label) ?? {
            date: label, requests: 0, input_tokens: 0, output_tokens: 0, cache_creation_tokens: 0,
            cache_read_tokens: 0, total_tokens: 0, cost: 0, actual_cost: 0,
          }
          buckets.set(label, { label, point, excluded })
        }
      }
      return [...buckets.values()]
    }
    const points = new Map(trend().map(point => [point.coverage_index + '/' + point.date, point]))
    const result: TrendSlot[] = []
    let covered = 0
    for (const segment of range.segments) {
      const excluded = Boolean(segment.reason_code)
      if (!excluded) covered++
      for (const label of bucketLabels(segment, local, hourly)) {
        result.push({ label, point: excluded ? null : points.get(covered + '/' + label) ?? null, excluded })
      }
    }
    return result
  })
  const rows = computed(() => slots.value.map(slot => slot.point))
  const labels = computed(() => slots.value.map(slot => slot.label))
  const tooltipFilter = ({ dataIndex }: { dataIndex: number }) => rows.value[dataIndex] !== null
  const gaps = computed(() => {
    const ranges: { start: number, end: number }[] = []
    slots.value.forEach((slot, index) => {
      if (!slot.excluded) return
      const previous = ranges[ranges.length - 1]
      if (previous?.end === index) previous.end++
      else ranges.push({ start: index, end: index + 1 })
    })
    return ranges
  })
  const plugins: Plugin<'line'>[] = [{
    id: 'usage-coverage',
    beforeDatasetsDraw({ ctx, chartArea, scales }) {
      if (!partial.value) return
      const label = t(localBasis.value ? 'usageCoverage.unverified' : 'usageCoverage.gapLabel')
      ctx.save()
      ctx.font = '12px sans-serif'
      ctx.textAlign = 'center'
      ctx.textBaseline = 'middle'
      const labelWidth = ctx.measureText(label).width
      for (const { start, end } of gaps.value) {
        const left = scales.x.getPixelForValue(start - 0.5)
        const right = scales.x.getPixelForValue(end - 0.5)
        ctx.fillStyle = withAlpha(palette.value.series[1], 0.12)
        ctx.fillRect(left, chartArea.top, right - left, chartArea.height)
        if (right - left >= labelWidth) {
          ctx.fillStyle = palette.value.ink
          ctx.fillText(label, (left + right) / 2, chartArea.top + chartArea.height / 2)
        }
      }
      ctx.restore()
    },
    beforeEvent(chart, { inChartArea, event }) {
      if (!partial.value || !inChartArea || event.x === null || event.y === null) return
      const index = chart.scales.x.getValueForPixel(event.x)
      if (index === undefined || rows.value[index] !== null) return
      // Index-mode interaction otherwise snaps to the nearest non-null point.
      if (chart.getActiveElements().length) {
        chart.setActiveElements([])
        chart.tooltip?.setActiveElements([], { x: event.x, y: event.y })
        chart.render()
      }
      return false
    },
  }]
  return { rows, labels, partial, localBasis, tooltipFilter, plugins, palette }
}
