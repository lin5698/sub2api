import { flushPromises, mount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import CaptchaChallenge from '@/components/CaptchaChallenge.vue'
import zh from '@/i18n/locales/zh/localCaptcha'
import en from '@/i18n/locales/en/localCaptcha'

const post = vi.hoisted(() => vi.fn())
vi.mock('@/api/client', () => ({ apiClient: { post } }))

const image = 'data:image/jpeg;base64,AAAA'
const piece = 'data:image/png;base64,AAAA'
const slide = { id: 'slide-1', expires_in: 100, kind: 'slide', image, piece, piece_y: 35, piece_size: 60 }
const click = { id: 'click-1', expires_in: 100, kind: 'click', image, fragments: [image, image, image] }
const rotate = { id: 'rotate-1', expires_in: 100, kind: 'rotate', image, piece, piece_size: 144 }
const proof = { token: 'opaque-proof', expires_in: 60 }
const context = { action: 'login', target: 'user@example.test' } as const
const base = '/auth/local-captcha'
const resolve = (data: unknown) => post.mockResolvedValueOnce({ data })
const i18n = createI18n({ legacy: false, locale: 'zh', messages: { zh: { localCaptcha: zh }, en: { localCaptcha: en } } })

function render() {
  return mount(CaptchaChallenge, {
    attachTo: document.body,
    props: { localEnabled: true, turnstileEnabled: false, turnstileSiteKey: '', tencentEnabled: false, tencentAppId: '' },
    global: { plugins: [i18n], stubs: { teleport: true } }
  })
}
let wrapper: ReturnType<typeof render>
function start() { return wrapper.vm.verifyAction(context.action, context.target) }
async function open(data = slide) {
  resolve(data)
  const result = start()
  await flushPromises()
  return { result }
}
async function tab(index: number) {
  await wrapper.findAll('[role=tab]')[index].trigger('click')
  await flushPromises()
}
function action(label: string) {
  const match = wrapper.findAll('button').find(button => button.text() === label)
  if (!match) throw new Error('Missing button ' + label)
  return match
}

beforeEach(() => {
  post.mockReset()
  i18n.global.locale.value = 'zh'
  wrapper = render()
})
afterEach(() => {
  wrapper.unmount()
  document.body.replaceChildren()
  vi.restoreAllMocks()
  vi.useRealTimers()
})

describe('local action verification', () => {
  it('only starts on submission and returns the adaptive proof once, without an image or third-party SDK', async () => {
    expect(post).not.toHaveBeenCalled()
    resolve(proof)
    const first = start()
    await expect(wrapper.vm.verifyAction('oauth_start', 'github')).resolves.toBeNull()
    await expect(first).resolves.toEqual({ token: proof.token, randstr: '' })
    expect(wrapper.find('[role=dialog]').exists()).toBe(false)
    expect(post).toHaveBeenCalledOnce()
    expect(post).toHaveBeenCalledWith(base + '/challenge', {
      ...context, kind: 'slide', environment: {
        platform: 'desktop', language: navigator.language, max_touch_points: 0, timezone_offset: new Date().getTimezoneOffset()
      }
    }, { signal: expect.any(AbortSignal) })
    expect(document.querySelector('script[src]')).toBeNull()
    expect(wrapper.emitted('verify')).toBeUndefined()
  })

  it('requires an operation, never resolving malformed or missing proofs as a successful verification', async () => {
    await expect(wrapper.vm.verifyAction()).resolves.toBeNull()
    expect(wrapper.emitted('error')).toHaveLength(1)
    expect(post).not.toHaveBeenCalled()
    resolve({ ...proof, token: '' })
    const result = start()
    await flushPromises()
    expect(wrapper.get('[role=alert]').text()).toBe(zh.unavailable)
    wrapper.vm.reset()
    await expect(result).resolves.toBeNull()
  })

  it('preserves the operation and sends the left edge in original image pixels on keyboard confirmation', async () => {
    const { result } = await open()
    const range = wrapper.get('input[type=range]')
    expect(range.attributes('max')).toBe('300')
    expect(action(zh.confirm).attributes('disabled')).toBeDefined()
    await range.trigger('keydown', { key: 'ArrowRight' })
    for (let i = 1; i <= 82; i++) await range.setValue(String(i))
    resolve(proof)
    await range.trigger('keydown', { key: 'Enter' })
    await expect(result).resolves.toEqual({ token: proof.token, randstr: '' })
    expect(post).toHaveBeenLastCalledWith(base + '/verify', expect.objectContaining({
      ...context, id: slide.id, answer: { x: 82 }, input: 'keyboard'
    }), expect.anything())
    const trace = post.mock.calls[1][1].trace
    expect(trace.length).toBeLessThanOrEqual(64)
    expect(trace.at(-1)).toEqual({ x: 112, y: 65, t: expect.any(Number) })
    expect(JSON.stringify(trace)).not.toContain('ArrowRight')
  })

  it('converts touch selection from a scaled picture, allows undo and submits three ordered centers', async () => {
    const { result } = await open()
    resolve(click)
    await tab(1)
    expect(wrapper.findAll('ol img')).toHaveLength(3)
    const target = wrapper.get('button[aria-label="' + zh.clickTarget + '"]')
    vi.spyOn(target.element, 'getBoundingClientRect').mockReturnValue(new DOMRect(10, 20, 180, 100))
    const select = async (clientX: number, clientY: number) => {
      await target.trigger('pointerdown', { pointerType: 'touch' })
      target.element.dispatchEvent(new MouseEvent('click', { clientX, clientY, detail: 1, bubbles: true }))
      await flushPromises()
    }
    await select(35, 40)
    await select(50, 77)
    await action(zh.undo).trigger('click')
    await select(80, 55)
    expect(action(zh.confirm).attributes('disabled')).toBeDefined()
    await select(160, 95)
    await select(130, 77)
    resolve(proof)
    await action(zh.confirm).trigger('click')
    await expect(result).resolves.toMatchObject({ token: proof.token })
    expect(post.mock.calls[2][1]).toMatchObject({ ...context, id: click.id, input: 'touch', answer: {
      points: [{ x: 50, y: 40 }, { x: 140, y: 70 }, { x: 300, y: 150 }]
    } })
  })

  it('navigates tabs without making requests and rotates clockwise in degrees', async () => {
    const { result } = await open()
    await wrapper.get('[role=tab]').trigger('keydown', { key: 'ArrowLeft' })
    expect(document.activeElement?.textContent?.trim()).toBe(zh.rotate)
    expect(post).toHaveBeenCalledOnce()
    resolve(rotate)
    await tab(2)
    const slider = wrapper.get('input[type=range]')
    await slider.trigger('pointerdown', { pointerType: 'mouse' })
    await slider.setValue('245')
    expect(wrapper.get('img.disk').attributes('style')).toContain('rotate(245deg)')
    resolve(proof)
    await action(zh.confirm).trigger('click')
    await expect(result).resolves.toMatchObject({ token: proof.token })
    expect(post.mock.calls[2][1]).toMatchObject({ ...context, id: rotate.id, input: 'pointer', answer: { angle: 245 } })
  })

  it('only samples movements inside the current picture, combining pointer and keyboard interaction', async () => {
    const { result } = await open()
    resolve(click)
    await tab(1)
    const target = wrapper.get('button[aria-label="' + zh.clickTarget + '"]')
    vi.spyOn(target.element, 'getBoundingClientRect').mockReturnValue(new DOMRect(10, 20, 180, 100))
    document.dispatchEvent(new MouseEvent('pointermove', { clientX: 48, clientY: 72 }))
    target.element.dispatchEvent(new MouseEvent('pointermove', { clientX: 35, clientY: 40 }))
    for (let i = 0; i < 3; i++) {
      await target.trigger('keydown', { key: 'ArrowRight' })
      await target.trigger('click')
    }
    resolve(proof)
    await action(zh.confirm).trigger('click')
    await expect(result).resolves.toMatchObject({ token: proof.token })
    const body = post.mock.calls[2][1]
    expect(body.input).toBe('mixed')
    expect(body.trace[0]).toMatchObject({ x: 50, y: 40 })
    expect(body.answer.points).toEqual([{ x: 188, y: 100 }, { x: 196, y: 100 }, { x: 204, y: 100 }])
  })
})

describe('verification lifecycle', () => {
  it('discards late results after a reset, and Escape restores focus to the previous control', async () => {
    const trigger = document.body.appendChild(document.createElement('button'))
    trigger.focus()
    let deliver!: (response: unknown) => void
    post.mockReturnValueOnce(new Promise(resolve => { deliver = resolve }))
    const first = start()
    const initialSignal = post.mock.calls[0][2].signal
    wrapper.vm.reset()
    expect(initialSignal.aborted).toBe(true)
    await expect(first).resolves.toBeNull()
    const { result } = await open()
    deliver({ data: proof })
    await flushPromises()
    expect(wrapper.find('[role=dialog]').exists()).toBe(true)
    expect(document.activeElement?.closest('[role=dialog]')).toBeTruthy()
    document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape' }))
    await expect(result).resolves.toBeNull()
    expect(document.activeElement).toBe(trigger)
    expect(document.body.classList.contains('modal-open')).toBe(false)
  })

  it('keeps only the latest tab when a previous challenge resolves late', async () => {
    await open()
    let deliver!: (response: unknown) => void
    post.mockReturnValueOnce(new Promise(resolve => { deliver = resolve }))
    await tab(1)
    resolve(rotate)
    await tab(2)
    deliver({ data: click })
    await flushPromises()
    expect(wrapper.get('[role=tab][aria-selected=true]').text()).toBe(zh.rotate)
    expect(wrapper.get('input').attributes('max')).toBe('359')
    expect(post.mock.calls[1][2].signal.aborted).toBe(true)
  })

  it('gets a fresh puzzle after an incorrect answer and prevents a duplicate submission', async () => {
    const { result } = await open()
    await wrapper.get('input').setValue('130')
    post.mockRejectedValueOnce({ reason: 'LOCAL_CAPTCHA_INVALID' })
    resolve({ ...slide, id: 'slide-2' })
    const button = action(zh.confirm)
    await Promise.all([button.trigger('click'), button.trigger('click')])
    await flushPromises()
    expect(post).toHaveBeenCalledTimes(3)
    expect(wrapper.get('[role=alert]').text()).toBe(zh.invalid)
    expect(wrapper.get<HTMLInputElement>('input').element.value).toBe('0')
    await wrapper.get('input').setValue('160')
    resolve(proof)
    await action(zh.confirm).trigger('click')
    await expect(result).resolves.toMatchObject({ token: proof.token })
    expect(post.mock.calls[3][1].id).toBe('slide-2')
  })

  it('handles a stale image, an expired countdown and rate-limited retries without a request loop', async () => {
    vi.useFakeTimers()
    const { result } = await open({ ...slide, expires_in: 1 })
    await vi.advanceTimersByTimeAsync(1000)
    expect(wrapper.get('[role=alert]').text()).toBe(zh.expired)
    expect(wrapper.find('input').exists()).toBe(false)
    resolve(slide)
    await action(zh.retry).trigger('click')
    await flushPromises()
    await wrapper.get('img').trigger('error')
    expect(wrapper.get('[role=alert]').text()).toBe(zh.imageError)
    post.mockRejectedValueOnce({ status: 429 })
    await action(zh.retry).trigger('click')
    await flushPromises()
    expect(wrapper.get('[role=alert]').text()).toBe(zh.limited)
    await vi.advanceTimersByTimeAsync(60000)
    expect(post).toHaveBeenCalledTimes(3)
    wrapper.vm.reset()
    await expect(result).resolves.toBeNull()
  })

  it('blocks remote images, including fragments, and permits manual review on a load error', async () => {
    i18n.global.locale.value = 'en'
    await open()
    resolve({ ...click, fragments: [image, 'https://example.test/unexpected.jpg', image] })
    await tab(1)
    expect(wrapper.find('img').exists()).toBe(false)
    expect(wrapper.get('[role=alert]').text()).toBe(en.unavailable)
    expect(action(en.manual).exists()).toBe(true)
  })

  it('settles when a provider disappears while a request is still in flight', async () => {
    post.mockReturnValueOnce(new Promise(() => {}))
    const result = start()
    await wrapper.setProps({ localEnabled: false })
    await expect(result).resolves.toBeNull()
    expect(post.mock.calls[0][2].signal.aborted).toBe(true)
  })
})

describe('manual review', () => {
  const request = { id: 'review-id', expires_in: 900 }
  async function ask() {
    vi.useFakeTimers()
    const { result } = await open()
    resolve(request)
    await action(zh.manual).trigger('click')
    await flushPromises()
    return { result }
  }

  it('only polls a visible, pending request and returns its proof once', async () => {
    const { result } = await ask()
    expect(wrapper.get('code').text()).toBe(request.id)
    wrapper.get<HTMLElement>('code').element.focus()
    await flushPromises()
    expect(document.getSelection()?.toString()).toBe(request.id)
    expect(post).toHaveBeenLastCalledWith(base + '/assistance', context, expect.anything())
    expect(wrapper.get('[role=timer]').text()).toContain('15:00')
    const visibility = vi.spyOn(document, 'hidden', 'get').mockReturnValue(true)
    await vi.advanceTimersByTimeAsync(9000)
    expect(post).toHaveBeenCalledTimes(2)
    visibility.mockReturnValue(false)
    resolve({ status: 'pending', expires_in: 890 })
    document.dispatchEvent(new Event('visibilitychange'))
    await flushPromises()
    expect(post).toHaveBeenLastCalledWith(base + '/assistance/status', { ...context, id: request.id }, expect.anything())
    resolve({ status: 'approved', ...proof })
    await vi.advanceTimersByTimeAsync(5000)
    await expect(result).resolves.toEqual({ token: proof.token, randstr: '' })
    await vi.advanceTimersByTimeAsync(60000)
    expect(post).toHaveBeenCalledTimes(4)
  })

  it('keeps the request ID after a transient failure, allows a manual status check and stops on rejection', async () => {
    const { result } = await ask()
    post.mockRejectedValueOnce({ status: 503 })
    await vi.advanceTimersByTimeAsync(5000)
    expect(wrapper.get('[role=alert]').text()).toBe(zh.unavailable)
    expect(wrapper.get('code').text()).toBe(request.id)
    resolve({ status: 'rejected', expires_in: 600 })
    await action(zh.check).trigger('click')
    await flushPromises()
    expect(wrapper.get('[role=alert]').text()).toBe(zh.rejected)
    expect(wrapper.find('code').exists()).toBe(false)
    await vi.advanceTimersByTimeAsync(60000)
    expect(post).toHaveBeenCalledTimes(4)
    wrapper.vm.reset()
    await expect(result).resolves.toBeNull()
  })

  it('ignores a late approval after the user goes back to images and enforces the overall time limit', async () => {
    const { result } = await ask()
    let deliver!: (response: unknown) => void
    post.mockReturnValueOnce(new Promise(resolve => { deliver = resolve }))
    await vi.advanceTimersByTimeAsync(6000)
    await vi.advanceTimersByTimeAsync(6000)
    expect(post).toHaveBeenCalledTimes(3)
    resolve(slide)
    await action(zh.back).trigger('click')
    await flushPromises()
    deliver({ data: { status: 'approved', ...proof } })
    await flushPromises()
    expect(wrapper.find('input[type=range]').exists()).toBe(true)
    resolve({ ...request, expires_in: 1200 })
    await action(zh.manual).trigger('click')
    await flushPromises()
    vi.setSystemTime(Date.now() + 901000)
    document.dispatchEvent(new Event('visibilitychange'))
    await flushPromises()
    expect(wrapper.get('[role=alert]').text()).toBe(zh.expired)
    expect(post).toHaveBeenCalledTimes(5)
    wrapper.vm.reset()
    await expect(result).resolves.toBeNull()
  })
})
