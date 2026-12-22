import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { runInNewContext } from 'node:vm'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { effectScope, nextTick, type EffectScope } from 'vue'

const html = readFileSync(resolve(__dirname, '../../../index.html'), 'utf8')
const page = new DOMParser().parseFromString(html, 'text/html')
const root = document.documentElement
let scope: EffectScope

function bootstrap() {
  const script = page.querySelector('script[nonce="__CSP_NONCE_VALUE__"]')
  expect(script).not.toBeNull()
  runInNewContext(script!.textContent!, { document, window, localStorage, Date })
}

async function startApp() {
  const scene = await import('../useScene')
  const theme = await import('../useTheme')
  const { setClassic } = await import('../useInterface')
  scope.run(() => {
    theme.initTheme()
    scene.initScene()
  })
  return { ...scene, ...theme, setClassic }
}

function expectScene(scene: string | undefined, color: string, frame?: number) {
  expect(root.dataset.scene).toBe(scene)
  expect(root.dataset.frame).toBe(frame === undefined ? undefined : String(frame))
  const metas = document.querySelectorAll<HTMLMetaElement>('meta[name="theme-color"]')
  expect(Array.from(metas, (meta) => meta.content)).toEqual([color, color])
}

beforeEach(() => {
  vi.resetModules()
  vi.useFakeTimers()
  vi.setSystemTime(new Date(2026, 11, 22, 8, 14, 59))
  scope = effectScope()
  localStorage.setItem('theme', 'light')
  page.querySelectorAll('meta[name="theme-color"]').forEach((meta) => document.head.append(meta.cloneNode()))
})

afterEach(() => {
  scope.stop()
  vi.useRealTimers()
  localStorage.clear()
  root.classList.remove('dark', 'classic')
  delete root.dataset.scene
  delete root.dataset.frame
  document.querySelectorAll('meta[name="theme-color"]').forEach((meta) => meta.remove())
})

describe('scene bootstrap and runtime', () => {
  it.each([
    ['signal', 'horizon', '#f8f6f0', '#050509'],
    ['sunset', 'sunset', '#fffaf4', '#180f0d'],
    ['lake', 'lake', '#fafdff', '#0a131b'],
    ['constructor', 'blue', '#f5f6f8', '#1f1f1f'],
    ['__proto__', 'blue', '#f5f6f8', '#1f1f1f']
  ])('restores %s safely before and after mount', async (saved, expected, light, dark) => {
    localStorage.setItem('sub2.home.scene', saved)
    bootstrap()
    expectScene(expected, light)
    const app = await startApp()
    expect(app.theme.value).toBe(expected)
    expectScene(expected, light)
    if (saved === 'signal') expect(localStorage.getItem('sub2.home.scene')).toBe('horizon')
    app.applyTheme(true)
    expectScene(expected, dark)
  })

  it.each([
    [0, 0, '#f4f6ff', '#0a0c22'],
    [315, 1, '#fff8fa', '#1a0e1a'],
    [495, 2, '#f5fbff', '#08101e'],
    [990, 3, '#fff8fd', '#160a20'],
    [1140, 4, '#f4fffa', '#041214'],
    [1290, 0, '#f4f6ff', '#0a0c22']
  ] as const)('uses the tide paper at minute %i before and after mount', async (time, frame, light, dark) => {
    localStorage.setItem('sub2.home.scene', 'tide')
    localStorage.setItem('sub2.scene.time', String(time))
    localStorage.setItem('theme', 'dark')
    bootstrap()
    expectScene('tide', dark, frame)
    const app = await startApp()
    expect(app.frameIndex.value).toBe(frame)
    expectScene('tide', dark, frame)
    app.applyTheme(false)
    expectScene('tide', light, frame)
  })

  it('tracks the wall clock, then follows the manual clock and clears stale frame data on exit', async () => {
    localStorage.setItem('sub2.home.scene', 'tide')
    localStorage.setItem('sub2.scene.time', '1440')
    bootstrap()
    expectScene('tide', '#fff8fa', 1)
    const app = await startApp()
    await vi.advanceTimersByTimeAsync(1000)
    expectScene('tide', '#f5fbff', 2)
    app.manual.value = 1200
    expectScene('tide', '#f4fffa', 4)
    await nextTick()
    expect(localStorage.getItem('sub2.scene.time')).toBe('1200')
    app.choose('sunset')
    expectScene('sunset', '#fffaf4')
    await nextTick()
    expect(localStorage.getItem('sub2.scene.time')).toBeNull()
    app.choose('lake')
    app.manual.value = 315
    expect(app.visibleFrames.value).toEqual([1, 2])
    expect(app.frame.value.mix).toBe(0.5)
    expectScene('lake', '#fafdff')
  })

  it('keeps classic mode isolated and restores the selected tide frame on return', async () => {
    localStorage.setItem('sub2.home.scene', 'tide')
    localStorage.setItem('sub2.scene.time', '1080')
    localStorage.setItem('sub2.interface', 'classic')
    bootstrap()
    expect(root.classList.contains('classic')).toBe(true)
    expectScene(undefined, '#f9fafb')
    const app = await startApp()
    expectScene(undefined, '#f9fafb')
    app.setClassic(false)
    expectScene('tide', '#fff8fd', 3)
    app.setClassic(true)
    app.applyTheme(true)
    expectScene(undefined, '#020617')
  })
})
