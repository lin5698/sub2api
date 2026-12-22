import { describe, expect, it, vi } from 'vitest'
import { LocalVideoError } from '@/utils/localVideo'
import { readMediaResponseStream } from '../mediaResponseStream'

const encoder = new TextEncoder()
const signal = new AbortController().signal
const frame = (value: object) => 'data: ' + JSON.stringify(value) + '\n\n'
const message = (text: string) => ({ type: 'message', content: [{ type: 'output_text', text }] })
const result = (...output: object[]) => ({ status: 'completed', output })
const complete = (...output: object[]) => frame({ type: 'response.completed', response: result(...output) })
const delta = (text: string, output_index = 0, content_index = 0) =>
  frame({ type: 'response.output_text.delta', output_index, content_index, delta: text })
const item = (text: string, output_index = 0) =>
  frame({ type: 'response.output_item.done', output_index, item: { ...message(text), status: 'completed' } })

function eventsResponse(body: BodyInit | null) {
  return new Response(body, { headers: { 'Content-Type': 'text/event-stream; charset=utf-8' } })
}

function stream(...chunks: Uint8Array[]) {
  return eventsResponse(new ReadableStream({
    start(controller) {
      for (const chunk of chunks) controller.enqueue(chunk)
      controller.close()
    }
  }))
}

async function expectIncomplete(response: Response) {
  const error = await readMediaResponseStream(response, signal).catch(error => error)
  expect(error).toBeInstanceOf(LocalVideoError)
  expect(error).toMatchObject({ code: 'incomplete', message: 'incomplete', cause: undefined })
  expect(response.body?.locked).toBeFalsy()
}

describe('media Responses event stream', () => {
  it.each(['text/plain', 'application/json', 'text/event-streaming', ''])('rejects a non-SSE content type %s before preview', async mime => {
    const body = delta('private') + complete(message('private'))
    const response = new Response(encoder.encode(body), { headers: mime ? { 'Content-Type': mime } : {} })
    const preview = vi.fn()
    await expect(readMediaResponseStream(response, signal, preview)).rejects.toMatchObject({ code: 'incomplete' })
    expect(preview).not.toHaveBeenCalled()
    expect(response.body?.locked).toBe(false)
  })

  it('handles split UTF-8 and CRLF, comments, multiple data lines and an unterminated final event', async () => {
    const bytes = encoder.encode([
      ': keepalive', '', 'id: 7', 'event: response.output_text.delta', 'data: {"type":"response.output_text.delta",',
      ': keepalive', 'data:"delta":"声🎶"}', '', 'data: {"type":"response.output_text.delta","delta":" 画"}', '',
      'event: response.completed', 'data: {"type":"response.completed","response":{"status":"completed","output":[]}}'
    ].join('\r\n'))
    const response = stream(...Array.from(bytes, byte => Uint8Array.of(byte)))
    const preview = vi.fn()
    await expect(readMediaResponseStream(response, signal, preview)).resolves.toEqual(result(message('声🎶 画')))
    expect(preview.mock.calls).toEqual([['声🎶'], [' 画']])
    expect(response.body?.locked).toBe(false)
  })

  it('previews only deltas as they arrive, finishes on completion and releases an open connection', async () => {
    let source!: ReadableStreamDefaultController<Uint8Array>
    const cancel = vi.fn()
    const response = eventsResponse(new ReadableStream({ start(controller) { source = controller }, cancel }))
    const preview = vi.fn()
    const answer = readMediaResponseStream(response, signal, preview)
    source.enqueue(encoder.encode(frame({ type: 'response.reasoning_text.delta', delta: 'hidden' }) + delta('音')))
    await vi.waitFor(() => expect(preview.mock.calls).toEqual([['音']]))
    source.enqueue(encoder.encode(delta('乐') + item('音乐') + complete({ ...message('音乐。'), id: 'hidden' })))
    await expect(answer).resolves.toEqual(result(message('音乐。')))
    expect(preview.mock.calls).toEqual([['音'], ['乐']])
    expect(cancel).toHaveBeenCalledOnce()
    expect(response.body?.locked).toBe(false)
  })

  it('reconstructs empty output from indexed done items and deltas without repeating text', async () => {
    const body = delta('末尾', 2, 1) + delta('开头', 2, 0) + delta('声', 1) + item('声音', 1) +
      frame({ type: 'response.output_item.done', output_index: 0, item: { type: 'reasoning', id: 'hidden' } }) +
      complete() + 'data: [DONE]\n\n'
    await expect(readMediaResponseStream(eventsResponse(body), signal)).resolves.toEqual(result(message('声音'), {
      type: 'message', content: [{ type: 'output_text', text: '开头' }, { type: 'output_text', text: '末尾' }]
    }))
  })

  it('accepts a complete final message without preview events or a DONE sentinel', async () => {
    const body = complete({ type: 'reasoning' }, message('画面')).replace(/\n/g, '\r')
    await expect(readMediaResponseStream(eventsResponse(body), signal)).resolves.toEqual(result(message('画面')))
  })

  it.each([
    ['empty stream', ''], ['partial delta', delta('partial')], ['done item only', item('partial')],
    ['DONE without completion', delta('partial') + 'data: [DONE]\n\n' + complete(message('late'))],
    ['empty completion', complete()], ['whitespace only', delta('  ') + complete()],
    ['invalid JSON', 'data: {private\n\n' + complete(message('late'))],
    ['invalid index', delta('partial', -1) + complete(message('late'))],
    ['mismatched type', 'event: response.failed\n' + complete(message('late'))],
    ['invalid done item', frame({ type: 'response.output_item.done', item: null }) + complete(message('late'))],
    ['invalid delta', frame({ type: 'response.output_text.delta', delta: 3 }) + complete(message('late'))],
    ['missing status', frame({ type: 'response.completed', response: { output: [message('text')] } })],
    ['failed status', frame({ type: 'response.completed', response: { status: 'failed', output: [message('text')] } })],
    ['embedded error', frame({ type: 'response.completed', response: { ...result(message('text')), error: { message: 'private' } } })],
    ['invalid output', delta('partial') + frame({ type: 'response.completed', response: { status: 'completed', output: {} } })],
    ['unfinished message', delta('partial') + complete({ ...message('text'), status: 'incomplete' })],
    ['invalid content', delta('partial') + complete({ type: 'message', content: [{ type: 'output_text', text: 42 }] })],
    ['tool call', delta('partial') + complete({ type: 'function_call', arguments: 'private' })],
    ['error event name', 'event: error\ndata: {"message":"private"}\n\n' + complete(message('late'))],
    ...['response.failed', 'response.incomplete', 'response.cancelled', 'error'].map(type => [
      type, delta('partial') + frame({ type, message: 'private' }) + complete(message('late'))
    ])
  ])('does not accept an invalid answer or expose upstream details for %s', async (_, body) => {
    await expectIncomplete(eventsResponse(body))
  })

  it('rejects invalid UTF-8, unavailable bodies and broken transports without exposing causes', async () => {
    await expectIncomplete(stream(encoder.encode('data: {"type":"response.output_text.delta","delta":"'),
      Uint8Array.of(0xff), encoder.encode('"}\n\n' + complete())))
    await expectIncomplete(eventsResponse(null))
    await expectIncomplete(eventsResponse(new ReadableStream({ start(controller) { controller.error(new Error('private')) } })))
  })

  it('bounds an unterminated event before EOF and cancels the source', async () => {
    const cancel = vi.fn()
    const response = eventsResponse(new ReadableStream({
      start(controller) { controller.enqueue(encoder.encode('data: ' + 'x'.repeat(2 * 1024 * 1024))) }, cancel
    }))
    await expectIncomplete(response)
    expect(cancel).toHaveBeenCalledOnce()
  })

  it('bounds the cumulative stream including ignored events', async () => {
    const comment = encoder.encode(': ' + 'x'.repeat(1024 * 1024) + '\n\n')
    await expectIncomplete(stream(...Array(16).fill(comment), encoder.encode(complete(message('late')))))
  })

  it('closes the response without reading or previewing if already aborted', async () => {
    const abort = new AbortController()
    abort.abort()
    const cancel = vi.fn(), preview = vi.fn()
    const response = eventsResponse(new ReadableStream({
      start(controller) { controller.enqueue(encoder.encode(delta('private'))) }, cancel
    }))
    await expect(readMediaResponseStream(response, abort.signal, preview)).rejects.toBe(abort.signal.reason)
    expect(cancel).toHaveBeenCalledOnce()
    expect(preview).not.toHaveBeenCalled()
    expect(response.body?.locked).toBe(false)
  })

  it('interrupts a pending read and releases its lock when aborted', async () => {
    const abort = new AbortController()
    const cancel = vi.fn()
    const response = eventsResponse(new ReadableStream({ cancel }))
    const answer = readMediaResponseStream(response, abort.signal)
    abort.abort()
    await expect(answer).rejects.toBe(abort.signal.reason)
    expect(cancel).toHaveBeenCalledOnce()
    expect(response.body?.locked).toBe(false)
  })

  it('stops within a chunk if cancelled by the first preview', async () => {
    const abort = new AbortController()
    const preview = vi.fn(() => abort.abort())
    const response = eventsResponse(delta('first') + delta('second') + complete(message('late')))
    await expect(readMediaResponseStream(response, abort.signal, preview)).rejects.toMatchObject({ name: 'AbortError' })
    expect(preview).toHaveBeenCalledOnce()
    expect(response.body?.locked).toBe(false)
  })
})
