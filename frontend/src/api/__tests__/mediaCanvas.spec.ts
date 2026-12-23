import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { keysAPI } from '../keys'
import { checkMP4Audio } from '@/utils/videoReader'
import { LocalVideoError } from '@/utils/localVideo'
import { buildGatewayUrl } from '../url'
import { generateMedia, listCanvasKeys, listCanvasModels, listMediaKeys, understandMedia, type MediaRequest } from '../mediaCanvas'
import type { ApiKey } from '@/types'

vi.mock('../keys', () => ({ keysAPI: { list: vi.fn(), getById: vi.fn() } }))
vi.mock('../url', { spy: true })
vi.mock('@/utils/videoReader', () => ({ checkMP4Audio: vi.fn() }))

const image: MediaRequest = { kind: 'image', keyId: 2, prompt: 'waves', model: 'gpt-image-1' }
const video: MediaRequest = { ...image, kind: 'video', model: 'grok-imagine-video' }
const active = { id: 2, status: 'active', key: 'dummy', name: 'art' }
const fetchMock = vi.fn()
const accepted = vi.fn()
const signal = new AbortController().signal
const json = (body: unknown) => new Response(JSON.stringify(body))

describe('media gateway', () => {
  beforeEach(() => {
    vi.stubGlobal('fetch', fetchMock)
    vi.mocked(keysAPI.getById).mockResolvedValue(active as Awaited<ReturnType<typeof keysAPI.getById>>)
  })
  afterEach(() => {
    vi.unstubAllGlobals()
    fetchMock.mockReset()
    vi.clearAllMocks()
    vi.useRealTimers()
  })

  const fileId = 'file-sub2-18181818-0000-4000-8000-111111111111'
  const read = { keyId: 2, file: new File(['video'], 'sample.mp4', { type: 'video/mp4' }),
    model: 'gpt-6.3-astra', mode: 'hosted_video' as const, question: 'What color?' }
  const tool = { type: 'video_read_call', execution: 'server', status: 'completed', modalities: ['frames'], video_metadata: { has_audio: true } }
  const message = { type: 'message', content: [{ type: 'output_text', text: 'blue' }] }
  const answer = { status: 'completed', output: [tool, message] }

  it('uploads, reads and deletes with one key; streaming is opt-in', async () => {
    fetchMock.mockResolvedValueOnce(json({ id: fileId })).mockResolvedValueOnce(json(answer)).mockResolvedValueOnce(json({ id: fileId, deleted: true }))
    await expect(understandMedia(read, signal)).resolves.toEqual({ text: 'blue', cleaned: true, hostedNotice: 'framesOnly' })
    expect(fetchMock.mock.calls.map(([url, init]) => [new URL(url).pathname, init.method, init.headers.Authorization])).toEqual([
      ['/v1/files', 'POST', 'Bearer dummy'], ['/v1/responses', 'POST', 'Bearer dummy'], ['/v1/files/' + fileId, 'DELETE', 'Bearer dummy']
    ])
    const form = fetchMock.mock.calls[0][1]
    expect(form.headers['Content-Type']).toBeUndefined()
    expect(form.body.get('purpose')).toBe('user_data')
    expect(form.body.get('model')).toBe(read.model)
    const body = JSON.parse(fetchMock.mock.calls[1][1].body)
    expect(body).toMatchObject({ store: false, stream: false, tools: [{ type: 'video_read', execution: 'server' }] })
    expect(body.input[0].content[0]).toEqual({ type: 'input_video_reference', execution: 'server', file_id: fileId })
  })

  it('distinguishes a reported audio read from a video that only has an audio track', async () => {
    for (const [extra, expected] of [
      [[{ ...tool, modalities: ['frames', 'audio'] }], undefined],
      [[tool, { ...tool, modalities: ['audio'] }], undefined],
      [[], 'noRead'],
      [[{ ...tool, status: 'failed' }], 'noRead']
    ] as const) {
      fetchMock.mockResolvedValueOnce(json({ id: fileId }))
        .mockResolvedValueOnce(json({ ...answer, output: [...extra, message] }))
        .mockResolvedValueOnce(json({ id: fileId, deleted: true }))
      const result = await understandMedia(read, signal)
      expect(result.hostedNotice).toBe(expected)
    }
    expect(fetchMock).toHaveBeenCalledTimes(12)
  })

  it.each([
    { status: 'incomplete' },
    { status: 'completed', incomplete_details: { reason: 'max_output_tokens' } }
  ])('does not present a partial hosted answer as success and still deletes the file %#', async fields => {
    fetchMock.mockResolvedValueOnce(json({ id: fileId })).mockResolvedValueOnce(json({ ...answer, ...fields }))
      .mockResolvedValueOnce(json({ id: fileId, deleted: true }))
    await expect(understandMedia(read, signal)).rejects.toMatchObject({ code: 'incomplete' })
    expect(fetchMock.mock.calls[2][1].method).toBe('DELETE')
  })

  it('uses the entire MP4 as an inline audio data URL only on explicit request, without Files or tools', async () => {
    fetchMock.mockResolvedValueOnce(json({ status: 'completed', output: [message] }))
    const file = new File([new Uint8Array([0, 0, 0, 24, 102, 116, 121, 112, 255])], 'private.MP4', { type: 'video/mp4' })
    const result = await understandMedia({ ...read, file, mode: 'mp4_audio' }, signal)
    expect(checkMP4Audio).toHaveBeenCalledWith(file, signal)
    expect(result).toEqual({ text: 'blue', cleaned: true })
    expect(fetchMock).toHaveBeenCalledOnce()
    const [url, options] = fetchMock.mock.calls[0]
    expect(url).toBe(location.origin + '/v1/responses')
    expect(JSON.parse(options.body)).toEqual({ model: read.model, stream: false, store: false, input: [
      { role: 'user', content: [{ type: 'input_audio', audio_url: 'data:audio/mp4;base64,AAAAGGZ0eXD/' },
        { type: 'input_text', text: read.question }] }
    ] })
  })

  it('rejects a wrong file, a partial selection and an oversized MP4 before resolving the key', async () => {
    const large = new File(['x'], 'large.mp4', { type: 'video/mp4' })
    Object.defineProperty(large, 'size', { value: 50 * 1024 ** 2 * 3 / 4 }) // prefix pushes it over the limit
    await expect(understandMedia({ ...read, mode: 'mp4_audio', file: large }, signal)).rejects.toMatchObject({ code: 'tooLarge' })
    await expect(understandMedia({ ...read, mode: 'mp4_audio', file: new File(['x'], 'clip.mov') }, signal)).rejects.toMatchObject({ code: 'invalid' })
    await expect(understandMedia({ ...read, mode: 'mp4_audio', range: { start: 0, end: 1 } }, signal)).rejects.toMatchObject({ code: 'invalid' })
    await expect(understandMedia({ ...read, mode: 'audio' }, signal)).rejects.toMatchObject({ code: 'invalid' })
    expect(keysAPI.getById).not.toHaveBeenCalled()
    expect(checkMP4Audio).not.toHaveBeenCalled()
    expect(fetchMock).not.toHaveBeenCalled()
  })

  it('checks for an audio track before resolving a key or sending a silent MP4', async () => {
    vi.mocked(checkMP4Audio).mockRejectedValueOnce(new LocalVideoError('noAudio'))
    await expect(understandMedia({ ...read, mode: 'mp4_audio' }, signal)).rejects.toMatchObject({ code: 'noAudio' })
    expect(keysAPI.getById).not.toHaveBeenCalled()
    expect(fetchMock).not.toHaveBeenCalled()
  })

  it('streams MP4 sound once without treating a failed stream as a completed answer', async () => {
    const onDelta = vi.fn()
    const events = [{ type: 'response.output_text.delta', delta: 'blue' }, { type: 'response.failed', response: { status: 'failed' } }]
    fetchMock.mockResolvedValueOnce(new Response(events.map(e => 'data: ' + JSON.stringify(e) + '\n\n').join(''),
      { headers: { 'Content-Type': 'text/event-stream' } }))
    await expect(understandMedia({ ...read, mode: 'mp4_audio', stream: true, onDelta }, signal)).rejects.toMatchObject({ code: 'incomplete' })
    expect(onDelta).toHaveBeenCalledWith('blue')
    expect(fetchMock).toHaveBeenCalledOnce()
    expect(JSON.parse(fetchMock.mock.calls[0][1].body).stream).toBe(true)
  })

  it('deletes an uploaded video after cancellation with a fresh signal', async () => {
    const op = new AbortController()
    fetchMock.mockResolvedValueOnce(json({ id: fileId })).mockImplementationOnce(() => {
      op.abort()
      throw op.signal.reason
    }).mockResolvedValueOnce(json({ id: fileId, deleted: true }))
    await expect(understandMedia(read, op.signal)).rejects.toMatchObject({ name: 'AbortError' })
    expect(fetchMock.mock.calls[2][1].method).toBe('DELETE')
    expect(fetchMock.mock.calls[2][1].signal.aborted).toBe(false)
  })

  it('preserves the answer when cleanup fails and never follows a provider URL', async () => {
    fetchMock.mockResolvedValueOnce(json({ id: fileId })).mockResolvedValueOnce(json(answer)).mockResolvedValueOnce(new Response('', { status: 502 }))
    await expect(understandMedia(read, signal)).resolves.toEqual({ text: 'blue', cleaned: false, fileId, hostedNotice: 'framesOnly' })
    fetchMock.mockResolvedValueOnce(json({ id: 'https://invalid.example/files' }))
    await expect(understandMedia(read, signal)).rejects.toMatchObject({ code: 'invalid' })
    expect(fetchMock).toHaveBeenCalledTimes(4)
  })

  it('sends inline audio without uploading or adding a video tool', async () => {
    fetchMock.mockResolvedValueOnce(json(answer))
    const file = new File(['wav'], 'sample.wav', { type: 'audio/wav' })
    await understandMedia({ ...read, file, mode: 'audio' }, signal)
    const body = JSON.parse(fetchMock.mock.calls[0][1].body)
    expect(body.input[0].content[0]).toEqual({ type: 'input_audio', audio_url: 'data:audio/wav;base64,d2F2' })
    expect(body.tools).toBeUndefined()
    expect(fetchMock).toHaveBeenCalledTimes(1)
  })

  it('pins uploaded audio to the requested alias and deletes it even if no route can answer', async () => {
    const file = new File(['wav'], 'sample.wav', { type: 'audio/wav' })
    fetchMock.mockResolvedValueOnce(json({ id: fileId })).mockResolvedValueOnce(Response.json({ error: { type: 'media_unavailable' } }, { status: 503 }))
      .mockResolvedValueOnce(json({ id: fileId, deleted: true }))
    await expect(understandMedia({ ...read, model: 'alias', file, mode: 'audio_file' }, signal)).rejects.toMatchObject({ code: 'unavailable' })
    expect(fetchMock.mock.calls[0][1].body.get('model')).toBe('alias')
    const body = JSON.parse(fetchMock.mock.calls[1][1].body)
    expect(body.model).toBe('alias')
    expect(body.input[0].content[0]).toEqual({ type: 'input_audio', file_id: fileId })
    expect(body.tools).toBeUndefined()
    expect(fetchMock.mock.calls[2][1].method).toBe('DELETE')
  })

  it.each([
    ['pricing_unavailable', 'pricing'], ['billing_service_error', 'failed'], ['media_unavailable', 'unavailable']
  ])('distinguishes a 503 %s from other gateway failures', async (type, code) => {
    fetchMock.mockResolvedValueOnce(Response.json({ error: { type } }, { status: 503 }))
    await expect(understandMedia(read, signal)).rejects.toMatchObject({ code })
    expect(fetchMock).toHaveBeenCalledTimes(1)
  })

  it('does not confirm a deletion for the wrong file', async () => {
    fetchMock.mockResolvedValueOnce(json({ id: fileId })).mockResolvedValueOnce(json(answer))
      .mockResolvedValueOnce(json({ id: 'other', deleted: true }))
    await expect(understandMedia(read, signal)).resolves.toMatchObject({ text: 'blue', cleaned: false })
  })

  it('does not upload a file to a different media route when the picker filter is overridden', async () => {
    await expect(understandMedia({ ...read, mode: 'audio_file' }, signal)).rejects.toMatchObject({ code: 'invalid' })
    expect(fetchMock).not.toHaveBeenCalled()
  })

  it('only keeps active key labels and routing IDs across pages', async () => {
    vi.mocked(keysAPI.list)
      .mockResolvedValueOnce({ items: [{ ...active, status: 'inactive' }], pages: 2 } as never)
      .mockResolvedValueOnce({ items: [{ ...active, group_id: 7, groups: [
        { role: 'normal', group_id: 9, position: 1 }, { role: 'normal', group_id: 7, position: 0 }, { role: 'ha', group_id: 10, position: 0 }
      ] }], pages: 2 } as never)
    expect(await listMediaKeys(signal)).toEqual([{ id: 2, name: 'art', groupIds: [7, 9] }])
    expect(keysAPI.list).toHaveBeenLastCalledWith(2, 100, { status: 'active' }, { signal })
  })

  it('loads complete active keys with their groups in descending order across pages', async () => {
    const first = { ...active, group_id: 17, group: { id: 17, platform: 'grok' } }
    const second = { ...active, id: 5, key: 'other', group_id: 18, group: { id: 18, platform: 'gemini' } }
    vi.mocked(keysAPI.list)
      .mockResolvedValueOnce({ items: [first, { ...active, id: 3, status: 'inactive' }], pages: 2 } as never)
      .mockResolvedValueOnce({ items: [{ ...active, id: 4, key: '' }, second], pages: 2 } as never)
    expect(await listCanvasKeys(signal)).toEqual([first, second])
    expect(keysAPI.list).toHaveBeenCalledTimes(2)
    for (const page of [1, 2]) {
      expect(keysAPI.list).toHaveBeenNthCalledWith(page, page, 100, {
        status: 'active', sort_by: 'created_at', sort_order: 'desc'
      }, { signal })
      expect(vi.mocked(keysAPI.list).mock.calls[page - 1][3]?.signal).toBe(signal)
    }
  })

  it('propagates a cancelled key request without requesting another page', async () => {
    const controller = new AbortController()
    vi.mocked(keysAPI.list).mockImplementationOnce((_, __, ___, options) => new Promise((_, reject) => {
      options!.signal!.addEventListener('abort', () => reject(controller.signal.reason), { once: true })
    }))
    const pending = listCanvasKeys(controller.signal)
    controller.abort()
    await expect(pending).rejects.toBe(controller.signal.reason)
    expect(keysAPI.list).toHaveBeenCalledTimes(1)
  })

  describe('listCanvasModels', () => {
    const key = { ...active, group_id: 17, group: { id: 17, platform: 'composite' } } as ApiKey
    const catalog = {
      key_id: 2, id: 17, platform: 'composite', rate_multiplier: 1.25,
      image_rate_independent: true, image_rate_multiplier: 0,
      video_rate_independent: true, video_rate_multiplier: 1.5,
      models: [
        { name: 'studio/film', platform: 'grok', pricing: { billing_mode: 'video', per_request_price: 0.1 } },
        { name: 'studio/print', platform: 'gemini', pricing: {
          billing_mode: 'image', intervals: [{ tier_label: '1K', per_request_price: 0.2 }]
        } }
      ]
    }

    it('loads the selected key catalog without sending a group hint or reusing a prior result', async () => {
      fetchMock.mockResolvedValueOnce(json(catalog)).mockResolvedValueOnce(json({ ...catalog, models: [] }))
      expect(await listCanvasModels(key, signal)).toMatchObject(catalog)
      expect((await listCanvasModels(key, signal)).models).toEqual([])
      expect(fetchMock).toHaveBeenCalledTimes(2)
      for (const [url, init] of fetchMock.mock.calls) {
        expect(url).toBe(location.origin + '/v1/sub2api/canvas-models')
        expect(init).toMatchObject({
          method: 'GET', headers: { Authorization: 'Bearer dummy' }, mode: 'same-origin',
          credentials: 'omit', redirect: 'error', cache: 'no-store'
        })
        expect(init.body).toBeUndefined()
        expect(init.signal).toBe(signal)
      }
    })

    it.each([
      { key_id: 3 }, { key_id: undefined }, { id: 18 }, { id: undefined }, { platform: 'grok' },
      { models: null }, { rate_multiplier: -1 }, { rate_multiplier: '1' },
      { image_rate_multiplier: -1 }, { image_rate_multiplier: null },
      { video_rate_multiplier: -1 }, { video_rate_multiplier: undefined }
    ])('rejects a stale identity or invalid catalog field %o', async fields => {
      fetchMock.mockResolvedValueOnce(json({ ...catalog, ...fields }))
      await expect(listCanvasModels(key, signal)).rejects.toMatchObject({ code: 'invalid' })
    })

    it.each([
      { billing_mode: 'video', intervals: 'broken' },
      { billing_mode: 'image', intervals: [null] }
    ])('rejects malformed $billing_mode tiers before rendering the catalog', async pricing => {
      const models = [{ ...catalog.models[0], pricing }]
      fetchMock.mockResolvedValueOnce(json({ ...catalog, models }))
      await expect(listCanvasModels(key, signal)).rejects.toMatchObject({ code: 'invalid' })
    })

    it('does not accept a catalog for a key without a loaded group', async () => {
      fetchMock.mockResolvedValueOnce(json(catalog))
      await expect(listCanvasModels({ ...key, group: undefined }, signal)).rejects.toMatchObject({ code: 'invalid' })
    })

    it('propagates cancellation while a catalog request is in flight', async () => {
      const controller = new AbortController()
      fetchMock.mockImplementationOnce((_, init) => new Promise((_, reject) => {
        init.signal.addEventListener('abort', () => reject(init.signal.reason), { once: true })
      }))
      const pending = listCanvasModels(key, controller.signal)
      controller.abort()
      await expect(pending).rejects.toBe(controller.signal.reason)
      expect(fetchMock).toHaveBeenCalledTimes(1)
    })

    it('rejects a denied catalog without exposing the server response or trying a public catalog', async () => {
      fetchMock.mockResolvedValueOnce(new Response('private detail', { status: 403 }))
      await expect(listCanvasModels(key, signal)).rejects.toMatchObject({ code: 'rejected', message: 'rejected' })
      expect(fetchMock).toHaveBeenCalledTimes(1)
    })
  })

  it('sends a single authenticated image POST and decodes base64', async () => {
    fetchMock.mockResolvedValueOnce(json({ data: [{ b64_json: 'iVBORw==' }] }))
    expect((await generateMedia(image, signal, accepted)).type).toBe('image/png')
    expect(fetchMock).toHaveBeenCalledTimes(1)
    expect(fetchMock).toHaveBeenCalledWith(`${location.origin}/v1/images/generations`, expect.objectContaining({
      method: 'POST', mode: 'same-origin', credentials: 'omit', redirect: 'error',
      headers: { Authorization: 'Bearer dummy', 'Content-Type': 'application/json' },
      body: JSON.stringify({ model: image.model, prompt: 'waves' })
    }))
  })

  it('loads public image URLs with no credentials', async () => {
    fetchMock.mockResolvedValueOnce(json({ data: [{ url: 'https://cdn.example/art.png' }] }))
      .mockResolvedValueOnce(new Response('png', { headers: { 'Content-Type': 'image/png' } }))
    await generateMedia(image, signal, accepted)
    const [url, init] = fetchMock.mock.calls[1]
    expect(url).toBe('https://cdn.example/art.png')
    expect(init.headers).toBeUndefined()
    expect(init.credentials).toBe('omit')
  })

  it('accepts an arbitrary catalog video ID as data and only posts to the fixed creation endpoint', async () => {
    const model = 'studio/clip-v3+fast'
    fetchMock.mockResolvedValueOnce(json({ request_id: 'accepted-7' }))
      .mockResolvedValueOnce(json({ status: 'done', video: { url: 'https://example.org/a.mp4' } }))
      .mockResolvedValueOnce(new Response('movie', { headers: { 'Content-Type': 'video/mp4' } }))
    expect((await generateMedia({ ...video, model }, signal, accepted)).type).toBe('video/mp4')
    expect(fetchMock.mock.calls[0][0]).toBe(location.origin + '/v1/videos/generations')
    expect(JSON.parse(fetchMock.mock.calls[0][1].body)).toEqual({ model, prompt: 'waves', duration: 8, resolution: '480p' })
    expect(accepted).toHaveBeenCalledWith('accepted-7')
    expect(keysAPI.list).not.toHaveBeenCalled()
  })

  it.each([
    { platform: 'grok', model: 'gallery/poster-v2', expected: 'b64_json' },
    { platform: 'composite', model: 'gallery/preview-v2', expected: 'b64_json' },
    { platform: 'openai', model: 'grok-named-alias', expected: undefined }
  ])('uses the key group protocol for images named $model', async ({ platform, model, expected }) => {
    vi.mocked(keysAPI.getById).mockResolvedValueOnce({ ...active, group: { platform, allow_image_generation: true } } as never)
    fetchMock.mockResolvedValueOnce(json({ data: [{ b64_json: 'iVBORw==' }] }))
    await generateMedia({ ...image, model }, signal, accepted)
    expect(fetchMock.mock.calls[0][0]).toBe(location.origin + '/v1/images/generations')
    const body = JSON.parse(fetchMock.mock.calls[0][1].body)
    expect(body.model).toBe(model)
    expect(body.response_format).toBe(expected)
    expect(body.size).toBe(platform === 'openai' ? undefined : '1024x1024')
  })

  it.each([
    { kind: 'text' }, { kind: 'constructor' }, { model: '' }, { model: '  ' }, { model: 'provider/*' },
    { model: 'clip\nmodel' }, { model: null }, { prompt: '' }, { prompt: null }, { keyId: 0 }, { keyId: -1 }
  ])('rejects invalid creation input %j before looking up credentials', async fields => {
    await expect(generateMedia({ ...video, ...fields } as MediaRequest, signal, accepted))
      .rejects.toMatchObject({ code: 'invalid' })
    expect(keysAPI.getById).not.toHaveBeenCalled()
    expect(fetchMock).not.toHaveBeenCalled()
  })

  it('allows status lookup even after the original model and input are no longer available', async () => {
    vi.mocked(keysAPI.getById).mockResolvedValueOnce({ ...active, group: { id: 8, allow_image_generation: false } } as never)
    fetchMock.mockResolvedValueOnce(json({ status: 'done', video: { url: 'https://example.org/a.mp4' } }))
      .mockResolvedValueOnce(new Response('movie', { headers: { 'Content-Type': 'video/mp4' } }))
    await generateMedia({ ...video, model: '', prompt: '', groupId: 7 }, signal, accepted, 'existing-8')
    expect(keysAPI.getById).toHaveBeenCalledWith(2)
    expect(keysAPI.list).not.toHaveBeenCalled()
    expect(fetchMock.mock.calls.map(([, options]) => options.method)).toEqual(['GET', 'GET'])
  })

  it.each([{ allow_image_generation: false }, { status: 'inactive' }])('refuses a create after the selected key loses its group permission %j', async group => {
    vi.mocked(keysAPI.getById).mockResolvedValueOnce({ ...active, group: { platform: 'grok', ...group } } as never)
    await expect(generateMedia(video, signal, accepted)).rejects.toMatchObject({ code: 'rejected' })
    expect(fetchMock).not.toHaveBeenCalled()
  })

  it.each([{ group: { id: 8 } }, { group_id: 8 }, {}])('refuses an outdated quote when the live group does not match %j', async changed => {
    vi.mocked(keysAPI.getById).mockResolvedValueOnce({ ...active, ...changed } as never)
    fetchMock.mockResolvedValueOnce(json({ data: [{ b64_json: 'iVBORw==' }] }))
    await expect(generateMedia({ ...image, groupId: 7 }, signal, accepted)).rejects.toMatchObject({ code: 'rejected' })
    expect(fetchMock).not.toHaveBeenCalled()
  })

  it.each([{ group: { id: 7 } }, { group_id: 7 }])('permits a matching active key group %j', async matching => {
    vi.mocked(keysAPI.getById).mockResolvedValueOnce({ ...active, ...matching } as never)
    fetchMock.mockResolvedValueOnce(json({ data: [{ b64_json: 'iVBORw==' }] }))
    await generateMedia({ ...image, groupId: 7 }, signal, accepted)
    expect(JSON.parse(fetchMock.mock.calls[0][1].body)).toEqual({ model: image.model, prompt: image.prompt })
  })

  it('polls and downloads using the job ID, ignoring upstream URLs', async () => {
    vi.useFakeTimers()
    fetchMock.mockResolvedValueOnce(json({ request_id: 'job-42' }))
      .mockResolvedValueOnce(json({ status: 'pending' }))
      .mockResolvedValueOnce(json({ status: 'done', video: { url: 'https://cdn.example/a.mp4' } }))
      .mockResolvedValueOnce(new Response('movie', { headers: { 'Content-Type': 'application/octet-stream' } }))
    const result = generateMedia(video, signal, accepted)
    await vi.advanceTimersByTimeAsync(3000)
    expect((await result).type).toBe('video/mp4')
    expect(accepted).toHaveBeenCalledWith('job-42')
    expect(fetchMock.mock.calls.map(([url, init]) => [url, init.method, init.headers.Authorization])).toEqual([
      [`${location.origin}/v1/videos/generations`, 'POST', 'Bearer dummy'],
      [`${location.origin}/v1/videos/job-42`, 'GET', 'Bearer dummy'],
      [`${location.origin}/v1/videos/job-42`, 'GET', 'Bearer dummy'],
      [`${location.origin}/v1/videos/job-42/content`, 'GET', 'Bearer dummy']
    ])
  })

  it('resumes a failed video status check without another POST', async () => {
    fetchMock.mockResolvedValueOnce(json({ status: 'failed' }))
    await expect(generateMedia(video, signal, accepted, 'job-1')).rejects.toMatchObject({ code: 'failed' })
    expect(fetchMock).toHaveBeenCalledTimes(1)
    expect(fetchMock.mock.calls[0][1].method).toBe('GET')
  })

  it.each([
    { video: { request_id: 'accepted-7' } },
    { video: { id: 'accepted-7' } },
    { video: { task_id: 'accepted-7' } },
    { data: { task_id: 'accepted-7' } },
    { request_id: ' ', data: { id: ' accepted-7 ' } }
  ])('retains the same nested task ID as the gateway for %j', async job => {
    fetchMock.mockResolvedValueOnce(json(job))
      .mockResolvedValueOnce(json({ status: ' DONE ', video: { url: 'https://example.org/a.mp4' } }))
      .mockResolvedValueOnce(new Response('movie', { headers: { 'Content-Type': 'video/mp4' } }))
    expect((await generateMedia(video, signal, accepted)).type).toBe('video/mp4')
    expect(accepted).toHaveBeenCalledWith('accepted-7')
    expect(fetchMock.mock.calls[1][0]).toBe(location.origin + '/v1/videos/accepted-7')
  })

  it('does not send an image generation request when given a recovery ID', async () => {
    await expect(generateMedia(image, signal, accepted, 'video-7')).rejects.toMatchObject({ code: 'invalid' })
    expect(keysAPI.getById).not.toHaveBeenCalled()
    expect(fetchMock).not.toHaveBeenCalled()
  })

  it.each(['', '../bad'])('rejects invalid recovery ID %j before looking up credentials', async id => {
    await expect(generateMedia(video, signal, accepted, id)).rejects.toMatchObject({ code: 'invalid' })
    expect(keysAPI.getById).not.toHaveBeenCalled()
    expect(fetchMock).not.toHaveBeenCalled()
  })

  it('does not start a status request after the accepted task was abandoned', async () => {
    const controller = new AbortController()
    fetchMock.mockResolvedValueOnce(json({ request_id: 'accepted-7' }))
    const result = generateMedia(video, controller.signal, async () => {
      await Promise.resolve()
      controller.abort()
    })
    await expect(result).rejects.toMatchObject({ name: 'AbortError' })
    expect(fetchMock).toHaveBeenCalledTimes(1)
  })

  it('does not use a key that was deactivated after selection', async () => {
    vi.mocked(keysAPI.getById).mockResolvedValueOnce({ ...active, status: 'inactive' } as never)
    await expect(generateMedia(image, signal, accepted)).rejects.toMatchObject({ code: 'rejected' })
    expect(fetchMock).not.toHaveBeenCalled()
  })

  it('stops before contacting a cross-origin gateway', async () => {
    vi.mocked(buildGatewayUrl).mockReturnValueOnce('https://other.example/v1/images/generations')
    await expect(generateMedia(image, signal, accepted)).rejects.toMatchObject({ code: 'rejected' })
    expect(fetchMock).not.toHaveBeenCalled()
  })

  it('rejects invalid paths and never follows them', async () => {
    fetchMock.mockResolvedValueOnce(json({ request_id: '../bad' }))
    await expect(generateMedia(video, signal, accepted)).rejects.toMatchObject({ code: 'invalid' })
    expect(fetchMock).toHaveBeenCalledTimes(1)
  })

  it('does not resubmit when the gateway refuses generation', async () => {
    fetchMock.mockResolvedValueOnce(new Response('private detail', { status: 403 }))
    await expect(generateMedia(image, signal, accepted)).rejects.toMatchObject({ code: 'rejected' })
    expect(fetchMock).toHaveBeenCalledTimes(1)
  })
})
