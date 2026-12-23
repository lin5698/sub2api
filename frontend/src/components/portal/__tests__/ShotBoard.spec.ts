import { afterEach, describe, expect, it, vi } from 'vitest'
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { VueFlow, type Viewport } from '@xyflow/vue'
import { reactive } from 'vue'
import ShotBoard from '../ShotBoard.vue'
import { nextShotPosition } from '../shotLayout'
import { newShot } from '../useCanvasProject'
import type { Project, Shot } from '../projects'

vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))
enableAutoUnmount(afterEach)

function shot(id: string, x: number, y = 0): Shot {
  return { localId: id, custom_id: id, prompt: 'Film ' + id, output_count: 1, duration: 3, reference_images: [], x, y }
}
function render(shots: Shot[]) {
  const project = reactive<Project>({ id: 'one', title: 'Board', x: -72, y: 39, zoom: 0.6, shots })
  const onViewport = (viewport: Viewport) => Object.assign(project, viewport)
  const wrapper = mount(ShotBoard, { props: { project, selectedId: shots[0].localId, locked: false, onViewport } })
  const flow = wrapper.getComponent(VueFlow)
  return { project, wrapper, flow }
}
function wheel(pane: Element) {
  pane.dispatchEvent(new WheelEvent('wheel', { bubbles: true, cancelable: true, deltaY: -30 }))
}

describe('shot placement', () => {
  it('fills the vacant position after removing the middle shot without covering the third shot', () => {
    const shots: Shot[] = []
    for (let i = 0; i < 3; i++) shots.push(newShot(shots))
    shots.splice(1, 1)
    shots.push(newShot(shots))
    expect(shots.map(({ x, y }) => [x, y])).toEqual([[0, 0], [620, 0], [310, 0]])
  })
  it('avoids the actual bounds of manually moved shots even when their origins are off grid', () => {
    // A spans the first two columns and also reaches 20px into the second row.
    expect(nextShotPosition([shot('a', 156, 80), shot('b', 615, -15)])).toEqual({ x: 620, y: 280 })
  })
  it('places a long storyboard without collisions', () => {
    const shots: Shot[] = []
    for (let i = 0; i < 200; i++) {
      const { x, y } = nextShotPosition(shots)
      shots.push(shot(String(i), x, y))
    }
    expect(new Set(shots.map(s => [s.x, s.y].join(','))).size).toBe(200)
  })
})

describe('shot board', () => {
  it('connects only active, non-self references, independently of story order', async () => {
    const c = shot('c', 620)
    c.reference_images = ['r1', 'r2', 'r3', 'r4'].map(id => ({ id, mime_type: 'image/png', data: 'YWJj' }))
    c.referenceSources = { r1: 'a', r2: 'a', r3: 'c', r4: 'removed', stale: 'b' }
    const { project, flow, wrapper } = render([shot('a', 0), shot('b', 310), c])
    await flushPromises()
    expect(flow.props('edges')).toMatchObject([{ source: 'a', target: 'c' }])
    expect(wrapper.get('[data-id="c"]').text()).toContain('portal.referenceLabel')
    project.shots.reverse()
    await flushPromises()
    expect(flow.props('edges')).toMatchObject([{ source: 'a', target: 'c' }])
    project.shots[0].reference_images = []
    await flushPromises()
    expect(flow.props('edges')).toEqual([])
    expect(wrapper.find('[data-id="c"] img').exists()).toBe(false)
  })
  it('keeps the cover when previewing another candidate and shows video status without autoplay', async () => {
    const a = shot('a', 0)
    a.outputs = ['data:image/png;base64,QQ==', 'data:image/png;base64,Qg==']
    a.coverIndex = 0
    a.picture = a.outputs[0]
    a.previewIndex = 1
    const { wrapper } = render([a, shot('b', 310)])
    await wrapper.setProps({ videoResults: { a: { state: 'waiting' }, b: { state: 'done', url: 'blob:file' } } })
    expect(wrapper.get('[data-id="a"] img').attributes('src')).toBe(a.picture)
    expect(wrapper.get('[data-id="a"]').text()).toContain('portal.coverLabel')
    expect(wrapper.get('[data-id="a"]').text()).toContain('mediaCanvas.waiting')
    expect(wrapper.get('video').attributes('autoplay')).toBeUndefined()
    expect(wrapper.get('video').attributes('src')).toBe('blob:file')
  })
  it('previews the current candidate before a cover is chosen and ignores obsolete picture-only references', async () => {
    const a = shot('a', 0)
    a.outputs = ['data:image/png;base64,QQ==', 'data:image/png;base64,Qg==']
    a.previewIndex = 1
    const b = shot('b', 310)
    b.picture = a.outputs[0]
    const { wrapper } = render([a, b])
    await flushPromises()
    expect(wrapper.get('[data-id="a"] img').attributes('src')).toBe(a.outputs[1])
    expect(wrapper.get('[data-id="a"]').text()).not.toContain('portal.coverLabel')
    expect(wrapper.find('[data-id="b"] img').exists()).toBe(false)
  })
  it('dispatches a single completed drag and keyboard steps, leaving history and data to the parent', async () => {
    const { wrapper, project, flow } = render([shot('a', 0), shot('b', 310)])
    await flushPromises()
    const card = wrapper.get('[data-id="b"] button')
    await card.trigger('click')
    expect(wrapper.emitted('select')).toEqual([['b']])
    flow.vm.$emit('nodeDrag', { node: { id: 'b', position: { x: 311, y: 12 } } })
    expect(wrapper.emitted('move')).toBeUndefined()
    flow.vm.$emit('nodeDragStop', { node: { id: 'b', position: { x: 331, y: 23 } } })
    expect(wrapper.emitted('move')).toEqual([['b', 331, 23]])
    expect(project.shots[1]).toMatchObject({ x: 310, y: 0 })
    await card.trigger('keydown', { key: 'ArrowLeft', shiftKey: true })
    expect(wrapper.emitted('move')?.[1]).toEqual(['b', 270, 0])
    project.shots[1].x = -231
    await flushPromises()
    expect(flow.props('nodes')?.[1].position.x).toBe(-231)
    await wrapper.setProps({ locked: true })
    await card.trigger('keydown', { key: 'ArrowUp' })
    expect(wrapper.emitted('move')).toHaveLength(2)
    expect(flow.props('nodesDraggable')).toBe(false)
  })
  it('uses the real Vue Flow drag path at a non-default zoom and persists only the final position', async () => {
    const { wrapper, project } = render([shot('a', 0), shot('b', 310)])
    await flushPromises()
    const card = wrapper.get('[data-id="b"] button').element
    const view = card.ownerDocument.defaultView!
    vi.spyOn(wrapper.get('.vue-flow').element, 'getBoundingClientRect').mockReturnValue(new DOMRect(0, 0, 800, 480))
    function mouse(target: EventTarget, name: string, clientX: number) {
      const event = new MouseEvent(name, { bubbles: true, cancelable: true, clientX, clientY: 94 })
      // jsdom rejects Vitest’s window proxy as a constructor argument. D3 uses view for drag listeners.
      Object.defineProperty(event, 'view', { value: view })
      target.dispatchEvent(event)
    }
    mouse(card, 'mousedown', 155)
    mouse(view, 'mousemove', 160)
    mouse(view, 'mousemove', 190)
    mouse(view, 'mousemove', 220)
    expect(wrapper.emitted('move')).toBeUndefined()
    mouse(view, 'mouseup', 220)
    await flushPromises()
    expect(wrapper.emitted('move')).toHaveLength(1)
    const [id, x, y] = wrapper.emitted('move')![0]
    expect(id).toBe('b')
    expect(x).toBeCloseTo(410)
    expect(y).toBeCloseTo(0)
    expect(project.shots[1].x).toBe(310)
  })
  it('fits a 200-shot board from its geometry and allows finding an offscreen shot', async () => {
    const shots = Array.from({ length: 200 }, (_, i) => shot(String(i), (i % 20) * 310, Math.floor(i / 20) * 280))
    const { wrapper } = render(shots)
    await flushPromises()
    // jsdom has no layout or ResizeObserver callbacks. Flow falls back to a 500 × 500 viewport.
    Object.defineProperties(wrapper.element, { clientWidth: { value: 500 }, clientHeight: { value: 500 } })
    expect(wrapper.findAll('.shot-card').length).toBeLessThan(20)
    expect(wrapper.find('[data-id="199"]').exists()).toBe(false)
    wrapper.vm.fit()
    await vi.waitFor(() => expect(wrapper.findAll('.shot-card')).toHaveLength(200))
    wrapper.vm.locate('199')
    await vi.waitFor(() => expect(wrapper.find('[data-id="0"]').exists()).toBe(false))
    expect(wrapper.find('[data-id="199"]').exists()).toBe(true)
  })
  it('publishes each zoom button change before the new percentage is visible, without waiting for the delayed end event', async () => {
    const { wrapper, project } = render([shot('a', 0)])
    await flushPromises()
    expect(wrapper.emitted('viewport')).toBeUndefined()
    await wrapper.get('[aria-label="mediaCanvas.zoomOut"]').trigger('click')
    expect(wrapper.get('.board-tools').text()).toContain('50%')
    expect(project.zoom).toBeCloseTo(0.5)
    await wrapper.get('[aria-label="mediaCanvas.zoomIn"]').trigger('click')
    expect(project.zoom).toBeCloseTo(0.6)
    expect(wrapper.emitted('viewport')).toHaveLength(2)
  })
  it('publishes the first wheel frame immediately and flushes only the latest pending frame before saving', async () => {
    const { wrapper, project } = render([shot('a', 0)])
    await flushPromises()
    const pane = wrapper.get('.vue-flow__pane').element
    wheel(pane)
    expect(project.zoom).toBeGreaterThan(0.6)
    const first = project.zoom
    wheel(pane)
    wheel(pane)
    expect(wrapper.emitted('viewport')).toHaveLength(1)
    wrapper.vm.flushViewport()
    expect(project.zoom).toBeGreaterThan(first)
    expect(wrapper.emitted('viewport')).toHaveLength(2)
    wrapper.vm.flushViewport()
    await flushPromises()
    expect(wrapper.get('.vue-flow__viewport').attributes('style')).toContain('scale(' + project.zoom + ')')
    expect(wrapper.emitted('viewport')).toHaveLength(2)
  })
  it('flushes the last wheel frame on gesture end and discards pending frames on project replacement', async () => {
    const { wrapper, project } = render([shot('a', 0)])
    await flushPromises()
    const pane = wrapper.get('.vue-flow__pane').element
    wheel(pane)
    wheel(pane)
    await vi.waitFor(() => expect(wrapper.emitted('viewport')).toHaveLength(2))
    expect(wrapper.get('.vue-flow__viewport').attributes('style')).toContain('scale(' + project.zoom + ')')
    wheel(pane)
    wheel(pane)
    const count = wrapper.emitted('viewport')!.length
    await wrapper.setProps({ project: { ...project, id: 'other', zoom: 0.75 } })
    wrapper.vm.flushViewport()
    expect(wrapper.emitted('viewport')).toHaveLength(count)
    expect(wrapper.get('.board-tools').text()).toContain('75%')
  })
  it('ignores a stationary first frame while still publishing the first actual movement', async () => {
    const { wrapper, flow, project } = render([shot('a', 0)])
    await flushPromises()
    const event = new MouseEvent('mousemove')
    const viewport = { x: project.x, y: project.y, zoom: project.zoom }
    flow.vm.$emit('move', { event, viewport })
    expect(wrapper.emitted('viewport')).toBeUndefined()
    flow.vm.$emit('move', { event, viewport: { ...viewport, x: 1 } })
    expect(project.x).toBe(1)
  })
  it.each([false, true])('anchors wheel and trackpad zoom at the pointer (pinch=%s)', async (ctrlKey) => {
    const { wrapper, project } = render([shot('a', 0)])
    await flushPromises()
    const initialZoom = project.zoom
    const wheel = new WheelEvent('wheel', {
      bubbles: true, cancelable: true, clientX: 126, clientY: 105, deltaY: -30, ctrlKey
    })
    wrapper.get('.vue-flow__pane').element.dispatchEvent(wheel)
    await vi.waitFor(() => expect(wrapper.emitted('viewport')).toHaveLength(1), { timeout: 3000 })
    const [viewport] = wrapper.emitted<[{ x: number; y: number; zoom: number }]>('viewport')![0]
    expect(viewport.zoom).toBeGreaterThan(initialZoom)
    expect((126 - viewport.x) / viewport.zoom).toBeCloseTo(330)
    expect((105 - viewport.y) / viewport.zoom).toBeCloseTo(110)
    expect(wrapper.emitted('move')).toBeUndefined()
    await wrapper.setProps({ project: { ...project, id: 'another', x: 8, y: 9, zoom: 0.75 } })
    await flushPromises()
    expect(wrapper.get('.vue-flow__viewport').attributes('style')).toContain('scale(0.75)')
  })
  it('reports the live zoom while restoring a narrow viewport without overwriting the saved desktop camera', async () => {
    const { wrapper, flow, project } = render([shot('a', 100)])
    await flushPromises()
    flow.vm.$emit('init', { viewport: { value: { x: 2, y: 1, zoom: .41 } } })
    await flushPromises()
    expect(wrapper.get('.board-tools > span').text()).toBe('41%')
    expect(project.zoom).toBe(.6)
  })
  it.each([
    [294, 250, 900, true], [364, 338, 525, true], [364, 338, 148, false], [780, 530, 900, false],
  ] as const)('opens a narrow board with the selected shot in reach (%i x %i, shot x=%i)', async (w, h, x, recenter) => {
    const { wrapper, flow } = render([shot('a', x)])
    await flushPromises()
    const area = wrapper.get('.work').element
    Object.defineProperties(area, { clientWidth: { value: w }, clientHeight: { value: h } })
    const setCenter = vi.fn()
    flow.vm.$emit('init', { setCenter })
    await flushPromises()
    expect(setCenter).toHaveBeenCalledTimes(recenter ? 1 : 0)
    if (recenter) {
      const [cx, cy, { zoom }] = setCenter.mock.calls[0]
      expect(cx).toBe(x + 124)
      expect(h / 2 + (220 - cy) * zoom).toBeLessThan(h - 58)
    }
  })
  it('restores a saved viewport, reports a completed pan and keeps fit separate from locating a shot', async () => {
    const { wrapper, flow } = render([shot('a', -300), shot('b', 310)])
    await flushPromises()
    expect(flow.props('defaultViewport')).toEqual({ x: -72, y: 39, zoom: 0.6 })
    expect(flow.props('fitView')).toBeFalsy()
    const fitView = vi.fn(), setCenter = vi.fn()
    flow.vm.$emit('init', { fitView, setCenter })
    const updated = { x: 132, y: 80, zoom: 0.8 }
    flow.vm.$emit('move', { event: new MouseEvent('mousemove'), viewport: updated })
    flow.vm.$emit('viewportChangeEnd', updated)
    expect(wrapper.emitted('viewport')).toEqual([[updated]])
    await wrapper.get('[aria-label="mediaCanvas.fit"]').trigger('click')
    expect(fitView).toHaveBeenCalledOnce()
    expect(setCenter).not.toHaveBeenCalled()
    await wrapper.get('[aria-label="portal.locateShot"]').trigger('click')
    expect(setCenter).toHaveBeenCalledOnce()
    expect(setCenter.mock.calls[0][0]).toBeLessThan(0)
    expect(wrapper.emitted('select')).toBeUndefined()
    await wrapper.get('[aria-label="portal.add"]').trigger('click')
    expect(wrapper.emitted('add')).toHaveLength(1)
    expect(wrapper.emitted('generate')).toBeUndefined()
  })
})
