import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { understandMedia } from '../mediaCanvas'
import { keysAPI } from '../keys'

const source = vi.hoisted(() => ({
  duration: 8, width: 640, height: 360, close: vi.fn(),
  audio: vi.fn(), frames: vi.fn()
}))
vi.mock('@/utils/videoReader', () => ({ openLocalVideo: vi.fn(async () => source) }))
vi.mock('../keys', () => ({ keysAPI: { getById: vi.fn() } }))
const fetchMock = vi.fn()
const file = new File(['secret-original-video-bytes'], 'my-private-video.mp4', { type: 'video/mp4' })
const base = { file, model: 'media-alias', keyId: 7, question: 'Where is the second speaker?', mode: 'local_av' as const }
const image = 'data:image/jpeg;base64,/9j/2Q=='
const audio = 'data:audio/wav;base64,UklGRg=='
const message = { type: 'message', content: [{ type: 'output_text', text: 'Green triangle' }] }
const call = {
  type: 'function_call', name: 'read_local_frames', call_id: 'call_local_1',
  arguments: JSON.stringify({ start_seconds: 5.5, end_seconds: 7.2 })
}
const result = (...output: object[]) => Response.json({ status: 'completed', output })
const body = (i: number) => JSON.parse(fetchMock.mock.calls[i][1].body)
const seek = { ...base, mode: 'local_seek' as const }
const signal = new AbortController().signal

beforeEach(() => {
  vi.stubGlobal('fetch', fetchMock)
  vi.mocked(keysAPI.getById).mockResolvedValue({ id: 7, key: 'dummy', status: 'active' } as never)
  source.audio.mockResolvedValue(audio)
  source.frames.mockResolvedValue([{ timestamp: 5.52, url: image }, { timestamp: 6.04, url: image }])
})
afterEach(() => {
  vi.unstubAllGlobals()
  vi.clearAllMocks()
  source.frames.mockReset()
  source.audio.mockReset()
  fetchMock.mockReset()
})

describe('local video via Responses', () => {
  it('rejects a truncated final answer even when marked completed', async () => {
    fetchMock.mockResolvedValueOnce(Response.json({
      status: 'completed', incomplete_details: { reason: 'max_output_tokens' }, output: [message]
    }))
    await expect(understandMedia(base, signal)).rejects.toMatchObject({ code: 'incomplete' })
    expect(fetchMock).toHaveBeenCalledOnce()
    expect(source.close).toHaveBeenCalledOnce()
  })

  it('streams real deltas for one local AV turn and keeps the routing marker and clip bounds', async () => {
    const onDelta = vi.fn()
    const events = [{ type: 'response.output_text.delta', delta: 'Green ' },
      { type: 'response.output_text.delta', delta: 'triangle' },
      { type: 'response.completed', response: { status: 'completed', output: [message] } }]
    fetchMock.mockResolvedValueOnce(new Response(events.map(e => 'data: ' + JSON.stringify(e) + '\n\n').join(''),
      { headers: { 'Content-Type': 'text/event-stream; charset=utf-8' } }))
    const answer = await understandMedia({ ...base, stream: true, onDelta, range: { start: 5, end: 7 } }, signal)
    expect(onDelta.mock.calls).toEqual([['Green '], ['triangle']])
    expect(answer).toMatchObject({ text: 'Green triangle', cleaned: true, analysis: { rounds: 1, start: 5, end: 7 } })
    expect(body(0)).toMatchObject({ model: base.model, stream: true, store: false, metadata: { sub2api_media_mode: 'local_av' } })
    expect(body(0).input[0].content).toContainEqual({ type: 'input_audio', audio_url: audio })
    expect(body(0).input[0].content).toContainEqual(expect.objectContaining({ type: 'input_image', image_url: image }))
    expect(fetchMock.mock.calls[0][1].headers.Accept).toBe('text/event-stream')
    expect(fetchMock).toHaveBeenCalledOnce()
    expect(source.close).toHaveBeenCalledOnce()
  })

  it('does not silently change a two-turn seek or native upload into a local stream', async () => {
    for (const mode of ['local_seek', 'hosted_video', 'audio_file'] as const) {
      await expect(understandMedia({ ...base, mode, stream: true }, signal)).rejects.toMatchObject({ code: 'invalid' })
    }
    expect(fetchMock).not.toHaveBeenCalled()
    expect(keysAPI.getById).not.toHaveBeenCalled()
  })

  it('accepts a 100 ms interval ending exactly at the video duration', async () => {
    fetchMock.mockResolvedValueOnce(result(message))
    source.frames.mockResolvedValueOnce([{ timestamp: 7.92, url: image }])
    const answer = await understandMedia({ ...base, range: { start: 7.9, end: 8 } }, signal)
    expect(answer).toMatchObject({ analysis: { start: 7.9, end: 8, timestamps: [7.92] } })
  })

  it('sends one same-origin request with the selected audio and timestamped images, never the source file', async () => {
    fetchMock.mockResolvedValueOnce(result(message))
    const answer = await understandMedia({ ...base, range: { start: 5, end: 7 } }, signal)
    expect(answer).toMatchObject({ text: 'Green triangle', cleaned: true, analysis: { start: 5, end: 7, timestamps: [5.52, 6.04], rounds: 1 } })
    expect(source.audio).toHaveBeenCalledWith(5, 7)
    expect(source.frames).toHaveBeenCalledWith(5, 7, 2)
    expect(fetchMock).toHaveBeenCalledTimes(1)
    expect(fetchMock).toHaveBeenCalledWith(location.origin + '/v1/responses', expect.objectContaining({
      method: 'POST', mode: 'same-origin', redirect: 'error', signal,
      headers: { Authorization: 'Bearer dummy', 'Content-Type': 'application/json' }
    }))
    expect(body(0)).toMatchObject({ model: base.model, stream: false, store: false, metadata: { sub2api_media_mode: 'local_av' } })
    expect(body(0).tools).toBeUndefined()
    const content = body(0).input[0].content
    expect(content).toContainEqual({ type: 'input_audio', audio_url: audio })
    expect(content.filter((p: { type: string }) => p.type === 'input_image')).toHaveLength(2)
    const raw = JSON.stringify(content)
    expect(raw).toContain('5.52')
    expect(raw).toContain('6.04')
    expect(raw).toContain(base.question)
    expect(raw).not.toContain(file.name)
    expect(raw).not.toContain('secret-original-video-bytes')
    expect(source.close).toHaveBeenCalledOnce()
  })
})

describe('local seek over two bounded turns', () => {
  it('only reads the model-selected window and replays the validated call under the original key', async () => {
    fetchMock.mockResolvedValueOnce(result({ type: 'reasoning', id: 'hidden' }, { ...call, other: 'untrusted' }))
      .mockResolvedValueOnce(result(message))
    const onProgress = vi.fn()
    const answer = await understandMedia({ ...seek, range: { start: 5, end: 8 }, onProgress }, signal)
    expect(answer).toMatchObject({ text: 'Green triangle', analysis: { start: 5, end: 8, timestamps: [5.52, 6.04], rounds: 2 } })
    expect(onProgress.mock.calls.flat()).toEqual(['audio', 'locating', 'frames', 'answering'])
    expect(source.audio).toHaveBeenCalledWith(5, 8)
    expect(source.audio).toHaveBeenCalledOnce()
    expect(source.frames).toHaveBeenCalledWith(5.5, 7.2, 4)
    expect(keysAPI.getById).toHaveBeenCalledOnce()
    expect(fetchMock).toHaveBeenCalledTimes(2)
    const [first, second] = [body(0), body(1)]
    for (const [url, options] of fetchMock.mock.calls) {
      expect(url).toBe(location.origin + '/v1/responses')
      expect(options.headers.Authorization).toBe('Bearer dummy')
      expect(options.body).not.toContain(file.name)
      expect(options.body).not.toContain('secret-original-video-bytes')
    }
    for (const request of [first, second]) {
      expect(request).toMatchObject({ model: base.model, stream: false, store: false, metadata: { sub2api_media_mode: 'local_seek' },
        parallel_tool_calls: false, tools: [{ type: 'function', name: call.name, strict: true,
          parameters: { additionalProperties: false, required: ['start_seconds', 'end_seconds'] } }] })
      expect(request.input[0].content).toContainEqual({ type: 'input_audio', audio_url: audio })
      expect(JSON.stringify(request.input[0])).toContain('[5, 8)')
      expect(JSON.stringify(request.input[0])).toContain(base.question)
    }
    expect(first.tool_choice).toBe('required')
    expect(JSON.stringify(first)).not.toContain(image)
    expect(second.tool_choice).toBe('none')
    expect(second.input[0]).toEqual(first.input[0])
    expect(second.input[1]).toEqual(call)
    expect(second.input[2]).toMatchObject({ type: 'function_call_output', call_id: call.call_id })
    expect(second.input[3].content).toContainEqual(expect.objectContaining({ type: 'input_image', image_url: image }))
    expect(JSON.stringify(second.input[3])).toContain('5.52')
    expect(second.input).toHaveLength(4)
    expect(source.close).toHaveBeenCalledOnce()
  })

  it.each([
    [message], [call, call], [{ ...call, name: 'other' }], [{ ...call, call_id: ' ' }], [{ ...call, call_id: 'a\nb' }],
    [{ ...call, status: 'incomplete' }], [{ ...call, arguments: null }], [{ ...call, arguments: '{' }],
    [{ ...call, arguments: '{"start_seconds":5.5,"end_seconds":7,"file":"other.mp4"}' }],
    [{ ...call, arguments: '{"start_seconds":3,"start_seconds":5.5,"end_seconds":7}' }],
    [{ ...call, arguments: '{"start_seconds":"5.5","end_seconds":7}' }],
    [{ ...call, arguments: '{"start_seconds":5.5,"end_seconds":1e999}' }],
    [{ ...call, arguments: '{"start_seconds":4,"end_seconds":5.5}' }],
    [{ ...call, arguments: '{"start_seconds":6,"end_seconds":8.01}' }],
    [{ ...call, arguments: '{"start_seconds":6,"end_seconds":6}' }],
    [call, { type: 'computer_call' }]
  ].map(output => ({ output })))('stops before reading frames for an invalid first turn %#', async ({ output }) => {
    fetchMock.mockResolvedValueOnce(result(...output))
    await expect(understandMedia({ ...seek, range: { start: 5, end: 8 } }, signal)).rejects.toMatchObject({ code: 'tool' })
    expect(source.frames).not.toHaveBeenCalled()
    expect(fetchMock).toHaveBeenCalledOnce()
    expect(source.close).toHaveBeenCalledOnce()
  })

  it('enforces the selected duration and a separate 30s tool window', async () => {
    const original = source.duration
    source.duration = 900
    try {
      await expect(understandMedia(seek, signal)).rejects.toMatchObject({ code: 'range' })
      expect(source.audio).not.toHaveBeenCalled()
      fetchMock.mockResolvedValueOnce(result({ ...call, arguments: '{"start_seconds":5,"end_seconds":36}' }))
      await expect(understandMedia({ ...seek, range: { start: 0, end: 600 } }, signal)).rejects.toMatchObject({ code: 'tool' })
      expect(source.frames).not.toHaveBeenCalled()
      expect(fetchMock).toHaveBeenCalledOnce()
    } finally { source.duration = original }
  })

  it.each([
    { status: 'failed' }, { status: 'completed', error: {} },
    { status: 'completed', incomplete_details: { reason: 'max_output_tokens' } }
  ])('does not continue on a failed response %#', async (fields) => {
    fetchMock.mockResolvedValueOnce(Response.json({ ...fields, output: [call] }))
    await expect(understandMedia(seek, signal)).rejects.toMatchObject({ code: 'tool' })
    expect(source.frames).not.toHaveBeenCalled()
    expect(fetchMock).toHaveBeenCalledOnce()
  })

  it.each([[], [{ timestamp: 5.48, url: image }], [{ timestamp: 7.2, url: image }]])('rejects empty or out-of-window frames %#', async (...frames) => {
    fetchMock.mockResolvedValueOnce(result(call))
    source.frames.mockResolvedValueOnce(frames)
    await expect(understandMedia(seek, signal)).rejects.toMatchObject({ code: 'noFrames' })
    expect(fetchMock).toHaveBeenCalledOnce()
  })

  it('stops when cancelled during decoding', async () => {
    const controller = new AbortController()
    fetchMock.mockResolvedValueOnce(result(call))
    source.frames.mockImplementationOnce(async () => { controller.abort(); return [] })
    await expect(understandMedia(seek, controller.signal)).rejects.toMatchObject({ name: 'AbortError' })
    expect(fetchMock).toHaveBeenCalledOnce()
    expect(source.close).toHaveBeenCalledOnce()
  })

  it('never retries a paid turn or accepts more tool calls', async () => {
    fetchMock.mockResolvedValueOnce(result(call)).mockResolvedValueOnce(result(call, message))
    await expect(understandMedia(seek, signal)).rejects.toMatchObject({ code: 'incomplete' })
    expect(fetchMock).toHaveBeenCalledTimes(2)
    fetchMock.mockResolvedValueOnce(result(call)).mockResolvedValueOnce(new Response('', { status: 502 }))
    await expect(understandMedia(seek, signal)).rejects.toMatchObject({ code: 'failed' })
    expect(fetchMock).toHaveBeenCalledTimes(4)
    expect(source.close).toHaveBeenCalledTimes(2)
  })

  it('does not send partial input or upload the source after a decode error', async () => {
    source.audio.mockRejectedValueOnce(new Error('unsupported codec'))
    await expect(understandMedia(seek, signal)).rejects.toMatchObject({ code: 'decode' })
    expect(source.close).toHaveBeenCalledOnce()
    expect(fetchMock).not.toHaveBeenCalled()
  })
})
