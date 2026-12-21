import { computed, ref, watch, watchEffect } from 'vue'
import { isClassic } from './useInterface'
import { syncThemeColor } from './useTheme'

const covers = {
  blue: '/gateway/hero.webp',
  sunset: '/gateway/sunset.webp',
  signal: '/gateway/orbit.webp',
  tide: '/gateway/slices.webp',
  lake: '/gateway/lake2.webp'
}
type Theme = keyof typeof covers
const stored = localStorage.getItem('sub2.home.scene')
const theme = ref<Theme>(stored && Object.keys(covers).includes(stored) ? (stored as Theme) : 'blue')
const savedTime = localStorage.getItem('sub2.scene.time')
const manual = ref<number | null>(
  savedTime !== null && Number.isInteger(+savedTime) && +savedTime >= 0 && +savedTime < 1440
    ? +savedTime
    : null
)
const paused = ref(localStorage.getItem('sub2.scene.paused') === 'true')
export function initScene() {
  watch(
    [theme, isClassic],
    ([value, classic]) => {
      const root = document.documentElement
      root.classList.toggle('classic', classic)
      if (classic) delete root.dataset.scene
      else root.dataset.scene = value
      syncThemeColor()
    },
    { immediate: true, flush: 'sync' }
  )
  watch(manual, (value) => {
    if (value === null) localStorage.removeItem('sub2.scene.time')
    else localStorage.setItem('sub2.scene.time', String(value))
  })
  watch(paused, (value) => localStorage.setItem('sub2.scene.paused', String(value)))
  watchEffect((cleanup) => {
    if (isClassic.value || !timed.value || manual.value !== null) return
    let timer: ReturnType<typeof setTimeout>
    function tick() {
      const date = new Date()
      now.value = date
      timer = setTimeout(tick, 60000 - (date.getTime() % 60000))
    }
    tick()
    cleanup(() => clearTimeout(timer))
  })
}
const timed = computed(() => theme.value === 'lake' || theme.value === 'tide')
function choose(key: Theme) {
  theme.value = key
  manual.value = null
  localStorage.setItem('sub2.home.scene', key)
}
const now = ref(new Date())
const minutes = computed(() => manual.value ?? now.value.getHours() * 60 + now.value.getMinutes())
const label = computed(() =>
  [Math.floor(minutes.value / 60), minutes.value % 60].map((n) => String(n).padStart(2, '0')).join(':')
)
const stops = [
  [0, 0],
  [240, 0],
  [390, 1],
  [600, 2],
  [900, 2],
  [1080, 3],
  [1200, 4],
  [1380, 0],
  [1440, 0]
]
const frame = computed(() => {
  const n = stops.findIndex(([at]) => at > minutes.value)
  const [start, a] = stops[n - 1],
    [end, b] = stops[n]
  return { a, b, mix: (minutes.value - start) / (end - start) }
})

const visibleFrames = computed(() =>
  frame.value.a === frame.value.b ? [frame.value.a + 1] : [frame.value.a + 1, frame.value.b + 1]
)

export { theme, paused, manual, timed, minutes, label, frame, visibleFrames, covers, choose }
