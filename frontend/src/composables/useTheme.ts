import { ref } from 'vue'
import { isClassic } from './useInterface'

/**
 * 主题状态的唯一入口。
 *
 * 为什么不让各组件自己 toggle：
 * 主题影响 documentElement 的 class、浏览器栏的 theme-color、以及 localStorage，
 * 三处必须同时改变才不出现「深色纸配浅色系统栏」这种破裂感。
 */

const STORAGE_KEY = 'theme'
// 必须与 design-system.css 各场景块的 --paper 一致（由 design-system.tokens.spec.ts 校验）。
// 手机浏览器栏的 theme-color 要跟着当前场景的纸色走，否则会在纸边上裂出一条异色。
const PAPER = {
  blue: { light: '#f5f6f8', dark: '#1f1f1f' },
  lake: { light: '#fafdff', dark: '#0a131b' },
  sunset: { light: '#fffaf4', dark: '#180f0d' },
  tide: { light: '#f4f6ff', dark: '#0a0c22' },
  horizon: { light: '#f8f6f0', dark: '#050509' }
} as const
const TIDE_PAPERS = [
  PAPER.tide,
  { light: '#fff8fa', dark: '#1a0e1a' },
  { light: '#f5fbff', dark: '#08101e' },
  { light: '#fff8fd', dark: '#160a20' },
  { light: '#f4fffa', dark: '#041214' }
] as const
type Scene = keyof typeof PAPER

function currentScene(): Scene {
  const scene = typeof document === 'undefined' ? undefined : document.documentElement.dataset.scene
  return scene && Object.keys(PAPER).includes(scene) ? (scene as Scene) : 'blue'
}

type Appearance = 'system'|'dark'|'light'
export const appearance = ref<Appearance>('system')
export function setAppearance(value: Appearance) {
  if (value==='system') {
    localStorage.removeItem(STORAGE_KEY)
    appearance.value='system'
    applyTheme(prefersDark(),false)
  } else applyTheme(value==='dark')
}

export const isDarkTheme = ref(false)

function prefersDark(): boolean {
  if (typeof window === 'undefined' || typeof window.matchMedia !== 'function') return false
  return window.matchMedia('(prefers-color-scheme: dark)').matches
}

function syncMeta(dark: boolean) {
  if (typeof document === 'undefined') return
  const scene = currentScene()
  const paper = scene === 'tide'
    ? TIDE_PAPERS[Number(document.documentElement.dataset.frame)] ?? PAPER.tide
    : PAPER[scene]
  const content = isClassic.value ? (dark ? '#020617' : '#f9fafb') : (dark ? paper.dark : paper.light)
  document
    .querySelectorAll('meta[name="theme-color"]')
    .forEach((meta) => meta.setAttribute('content', content))
}

export function syncThemeColor() {
  syncMeta(isDarkTheme.value)
}

export function applyTheme(dark: boolean, persist = true) {
  if (typeof document === 'undefined') return
  isDarkTheme.value = dark
  document.documentElement.classList.toggle('dark', dark)
  syncMeta(dark)
  if (persist) {
    appearance.value=dark?'dark':'light'
    try {
      localStorage.setItem(STORAGE_KEY, dark ? 'dark' : 'light')
    } catch {
      // 隐私模式下 localStorage 可能抛错，主题仍然生效
    }
  }
}

/** 启动时调用：读存储 → 回落到系统偏好。只读不写，避免首屏覆盖用户系统设置。 */
export function initTheme(): boolean {
  if (typeof window === 'undefined') return false
  let saved: string | null = null
  try {
    saved = localStorage.getItem(STORAGE_KEY)
  } catch {
    saved = null
  }
  appearance.value=saved==='light'||saved==='dark'?saved:'system'
  const dark = saved === 'dark' || (saved !== 'light' && prefersDark())
  applyTheme(dark, false)
  return dark
}

export function toggleTheme() {
  applyTheme(!isDarkTheme.value, true)
  return isDarkTheme.value
}

/** 跟随系统：用户没有显式选过主题时才生效 */
export function watchSystemTheme() {
  if (typeof window === 'undefined' || typeof window.matchMedia !== 'function') return () => {}
  const query = window.matchMedia('(prefers-color-scheme: dark)')
  const handler = (event: MediaQueryListEvent) => {
    let saved: string | null = null
    try {
      saved = localStorage.getItem(STORAGE_KEY)
    } catch {
      saved = null
    }
    if (saved === 'dark' || saved === 'light') return
    applyTheme(event.matches, false)
  }
  query.addEventListener('change', handler)
  return () => query.removeEventListener('change', handler)
}
