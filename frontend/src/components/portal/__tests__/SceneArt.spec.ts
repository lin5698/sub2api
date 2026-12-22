import { enableAutoUnmount, mount } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { h, nextTick } from 'vue'
import { paused, theme } from '@/composables/useScene'
import SceneArt from '../SceneArt.vue'

vi.mock('@/composables/useScene', async () => {
  const { ref } = await import('vue')
  return { theme: ref('horizon'), paused: ref(false) }
})

const frames = new Map<number, FrameRequestCallback>()
const listeners = new Set<() => void>()
let reduced = false

function changeMotionPreference(value: boolean) {
  reduced = value
  listeners.forEach(listener => listener())
}

function advanceFrame(now: number) {
  const callbacks = Array.from(frames.values())
  frames.clear()
  callbacks.forEach(callback => callback(now))
}

beforeEach(() => {
  theme.value = 'horizon'
  paused.value = false
  reduced = false
  frames.clear()
  listeners.clear()
  let id = 0
  vi.stubGlobal('requestAnimationFrame', (callback: FrameRequestCallback) => {
    frames.set(++id, callback)
    return id
  })
  vi.stubGlobal('cancelAnimationFrame', (handle: number) => frames.delete(handle))
  vi.stubGlobal('matchMedia', () => ({
    get matches() { return reduced },
    addEventListener: (event: string, listener: () => void) => {
      if (event === 'change') listeners.add(listener)
    },
    removeEventListener: (event: string, listener: () => void) => {
      if (event === 'change') listeners.delete(listener)
    }
  }))
})

afterEach(() => vi.unstubAllGlobals())
enableAutoUnmount(afterEach)

describe('SceneArt', () => {
  it('freezes the orbit without scheduling frames or jumping ahead on resume', async () => {
    const wrapper = mount(SceneArt)
    const flows = wrapper.findAll('.h-flow')
    expect(flows).toHaveLength(2)
    for (const flow of flows) expect(flow.findAll('path:not(.h-streak)')).toHaveLength(88)
    expect(wrapper.findAll('.h-dust circle')).toHaveLength(130)
    const particle = wrapper.get('.h-dust circle')
    const initial = particle.attributes('cx')
    advanceFrame(100)
    advanceFrame(300)
    const current = particle.attributes('cx')
    expect(current).not.toBe(initial)
    paused.value = true
    await nextTick()
    expect(wrapper.classes()).toContain('paused')
    expect(frames.size).toBe(0)
    paused.value = false
    await nextTick()
    expect(frames.size).toBe(1)
    advanceFrame(120000)
    expect(particle.attributes('cx')).toBe(current)
    advanceFrame(120200)
    expect(particle.attributes('cx')).not.toBe(current)
  })

  it('reacts to reduced motion changes and releases callbacks on scene change and unmount', async () => {
    reduced = true
    const wrapper = mount(SceneArt)
    expect(wrapper.findAll('.h-dust circle')).toHaveLength(130)
    expect(frames.size).toBe(0)
    changeMotionPreference(false)
    await nextTick()
    expect(frames.size).toBe(1)
    changeMotionPreference(true)
    await nextTick()
    expect(frames.size).toBe(0)
    paused.value = true
    changeMotionPreference(false)
    await nextTick()
    expect(frames.size).toBe(0)
    theme.value = 'sunset'
    await nextTick()
    expect(listeners.size).toBe(0)
    expect(wrapper.find('.bg-sunset').exists()).toBe(true)
    theme.value = 'horizon'
    await nextTick()
    expect(wrapper.findAll('.h-dust circle')).toHaveLength(130)
    expect(frames.size).toBe(0)
    paused.value = false
    await nextTick()
    expect(frames.size).toBe(1)
    expect(listeners.size).toBe(1)
    theme.value = 'blue'
    await nextTick()
    expect(frames.size).toBe(0)
    expect(listeners.size).toBe(0)
    theme.value = 'horizon'
    await nextTick()
    expect(frames.size).toBe(1)
    wrapper.unmount()
    expect(frames.size).toBe(0)
    expect(listeners.size).toBe(0)
  })

  it.each(['horizon', 'tide'] as const)('scopes %s SVG references to each instance', (scene) => {
    theme.value = scene
    const wrapper = mount({ render: () => h('div', [h(SceneArt), h(SceneArt)]) })
    const allIds = wrapper.findAll('defs [id]').map(el => el.attributes('id'))
    expect(allIds).toHaveLength(scene === 'horizon' ? 10 : 6)
    expect(new Set(allIds).size).toBe(allIds.length)
    for (const art of wrapper.findAll('.scene-bg')) {
      const urls = art.findAll('defs [id]').map(el => 'url(#' + el.attributes('id') + ')')
      if (scene === 'horizon') {
        const { style } = art.get<HTMLElement>('.bg-horizon').element
        expect(style.getPropertyValue('--h-flow')).toBe(urls[1])
        expect(style.getPropertyValue('--h-glow')).toBe(urls[2])
        expect(art.get('.h-halo').attributes('fill')).toBe(urls[0])
        expect(art.findAll('[clip-path]').map(el => el.attributes('clip-path'))).toEqual(urls.slice(3))
      } else {
        expect(art.get('.tide-svg').attributes('fill')).toBe('none')
        expect(art.findAll('path').map(path => path.attributes('stroke'))).toEqual([
          ...urls, urls[0], urls[1]
        ])
      }
    }
  })
})
