import {
  LocalVideoError, validLocalRange,
  type LocalAnalysis, type LocalFrame, type LocalMode, type LocalProgress, type LocalRange
} from '@/utils/localVideo'

export type LocalOptions = {
  stream?: boolean
  range?: LocalRange
  onProgress?: (stage: LocalProgress) => void
}

type LocalRequest = LocalOptions & { model: string; question: string; file: File; mode: LocalMode }
export type MediaOutput = {
  execution?: string; modalities?: string[]
  type: string; status?: string; name?: string; call_id?: string; arguments?: string
  content?: { type: string; text?: string }[]
}
export type ResponseBody = { status?: string; error?: unknown; incomplete_details?: unknown; output?: MediaOutput[] }
const text = (value: string) => ({ type: 'input_text', text: value })
const user = (content: object[]) => ({ role: 'user', content })
const reader = {
  type: 'function', name: 'read_local_frames', strict: true,
  description: 'Read one interval of up to 30 seconds in the selected clip. Use absolute seconds in the original video.',
  parameters: {
    type: 'object', additionalProperties: false,
    properties: { start_seconds: { type: 'number' }, end_seconds: { type: 'number' } },
    required: ['start_seconds', 'end_seconds']
  }
}

function imageParts(frames: LocalFrame[]) {
  return frames.flatMap(({ timestamp, url }) => [
    text('Frame at ' + timestamp + ' s'), { type: 'input_image', image_url: url, detail: 'auto' }
  ])
}

export function completedMediaOutput(result: ResponseBody, error: 'tool' | 'incomplete' = 'incomplete') {
  if (result?.status !== 'completed' || result.error != null || result.incomplete_details != null ||
      !Array.isArray(result.output) || result.output.some(item => !item)) {
    throw new LocalVideoError(error)
  }
  return result.output
}

function completed(result: ResponseBody, error: 'tool' | 'incomplete') {
  const output = completedMediaOutput(result, error)
  if (output.some(item => item.status !== undefined && item.status !== 'completed')) throw new LocalVideoError(error)
  return output.filter(item => item.type !== 'reasoning')
}

function answer(result: ResponseBody) {
  const messages = completed(result, 'incomplete')
  if (messages.some(item => item.type !== 'message' || !Array.isArray(item.content))) throw new LocalVideoError('incomplete')
  const value = messages.flatMap(item => item.content?.filter(p => p?.type === 'output_text' && typeof p.text === 'string')
    .map(p => p.text) ?? []).join('\n').trim()
  if (!value) throw new LocalVideoError('incomplete')
  return value
}

function requestedFrames(result: ResponseBody, range: LocalRange) {
  const calls = completed(result, 'tool').filter(item => item.type !== 'message')
  const call = calls[0]
  if (calls.length !== 1 || call.type !== 'function_call' || call.name !== reader.name ||
      typeof call.call_id !== 'string' || !call.call_id || /[\s\p{Cc}]/u.test(call.call_id) ||
      typeof call.arguments !== 'string' || call.arguments.length > 1024) throw new LocalVideoError('tool')
  let args
  try {
    args = JSON.parse(call.arguments)
  } catch (error) {
    throw new LocalVideoError('tool', error)
  }
  const start = args?.start_seconds, end = args?.end_seconds
  // Exactly two numeric fields have one separator. JSON.parse alone collapses duplicate keys.
  if (!Number.isFinite(start) || !Number.isFinite(end) || call.arguments.split(',').length !== 2 ||
      start < range.start || end > range.end || end <= start || end - start > 30) throw new LocalVideoError('tool')
  // Rebuild only the validated call. Do not replay opaque model output or provider IDs.
  return { start, end, call: { type: call.type, name: call.name, call_id: call.call_id, arguments: call.arguments } }
}

// Keep decoder failures separate from gateway failures. Never retry a paid turn on an error.
async function decode<T>(signal: AbortSignal, read: () => Promise<T>) {
  signal.throwIfAborted()
  try {
    const value = await read()
    signal.throwIfAborted()
    return value
  } catch (error) {
    signal.throwIfAborted()
    if (error instanceof LocalVideoError) throw error
    throw new LocalVideoError('decode', error)
  }
}

export async function analyzeLocalVideo(
  { file, model, mode, question, range, onProgress, stream = false }: LocalRequest,
  signal: AbortSignal,
  send: (payload: object) => Promise<ResponseBody>
): Promise<{ text: string; cleaned: true; analysis: LocalAnalysis }> {
  const { openLocalVideo } = await import('@/utils/videoReader')
  const source = await openLocalVideo(file, signal)
  try {
    const clip = range ?? { start: 0, end: source.duration }
    if (!validLocalRange(clip, source.duration)) throw new LocalVideoError('range')
    const { start, end } = clip
    onProgress?.('audio')
    const audio = { type: 'input_audio', audio_url: await decode(signal, () => source.audio(start, end)) }
    const timing = text('Audio covers [' + start + ', ' + end + ') seconds of the original video. Use original timestamps. ' +
      'Answer in the language of the question. Distinguish sampled images from continuous video.')
    const common = { model, store: false, stream, metadata: { sub2api_media_mode: mode } }
    const read = async (from: number, to: number, count: number) => {
      onProgress?.('frames')
      const frames = await decode(signal, () => source.frames(from, to, count))
      if (!frames.length || frames.length > count || frames.some(f => !(f.timestamp >= from && f.timestamp < to))) {
        throw new LocalVideoError('noFrames')
      }
      return frames
    }
    let frames: LocalFrame[]
    let payload: object
    if (mode === 'local_seek') {
      const first = user([timing, audio, text(question), text('Listen and call read_local_frames once. ' +
        'Choose a relevant interval of up to 30 seconds within the selected clip using original timestamps.')])
      const tools = { tools: [reader], parallel_tool_calls: false }
      onProgress?.('locating')
      const result = await send({ ...common, ...tools, input: [first], tool_choice: 'required' })
      signal.throwIfAborted()
      const request = requestedFrames(result, clip)
      const { call, start: from, end: to } = request
      frames = await read(from, to, Math.min(8, Math.max(4, Math.ceil(2 * (to - from)))))
      payload = { ...common, ...tools, tool_choice: 'none', input: [
        first, call,
        { type: 'function_call_output', call_id: call.call_id, output: 'Frames from [' + from + ', ' + to + ') s follow in the next message.' },
        user([...imageParts(frames), text('Answer the original question using the audio and these frames.')])
      ] }
    } else {
      frames = await read(start, end, Math.min(24, Math.ceil(end - start)))
      payload = { ...common, input: [user([timing, audio, ...imageParts(frames), text(question)])] }
    }
    onProgress?.('answering')
    const response = await send(payload)
    signal.throwIfAborted()
    return { text: answer(response), cleaned: true, analysis: {
      start, end, timestamps: frames.map(f => f.timestamp), rounds: mode === 'local_seek' ? 2 : 1
    } }
  } finally {
    source.close()
  }
}
