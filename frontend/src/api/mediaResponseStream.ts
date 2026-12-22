import { LocalVideoError } from '@/utils/localVideo'

type Message = { type: 'message'; content: { type: 'output_text'; text: string }[] }
type MediaResponse = { status: 'completed'; output: Message[] }

const maxEventChars = 2 * 1024 * 1024
const maxStreamBytes = 16 * 1024 * 1024

function incomplete(): never {
  throw new LocalVideoError('incomplete')
}

function record(value: unknown) {
  if (!value || typeof value !== 'object' || Array.isArray(value)) incomplete()
  return value as Record<string, unknown>
}

function index(value: unknown) {
  if (value === undefined) return 0
  if (typeof value !== 'number' || !Number.isSafeInteger(value) || value < 0) incomplete()
  return value
}

function ordered<T>(items: Map<number, T>) {
  return [...items.entries()].sort(([a], [b]) => a - b).map(([, item]) => item)
}

// Keep only the answer. Never forward provider IDs, reasoning, tool calls or error payloads.
function message(value: unknown): Message | undefined {
  const item = record(value)
  if (item.status !== undefined && item.status !== 'completed') incomplete()
  if (item.type === 'reasoning') return
  if (item.type !== 'message' || !Array.isArray(item.content)) incomplete()
  const content = item.content.map(value => {
    const part = record(value)
    if (part.type !== 'output_text' || typeof part.text !== 'string') incomplete()
    return { type: 'output_text' as const, text: part.text }
  })
  return { type: 'message', content }
}

async function* events(reader: ReadableStreamDefaultReader<Uint8Array>, signal: AbortSignal) {
  const decoder = new TextDecoder('utf-8', { fatal: true })
  let bytes = 0, chars = 0
  let line = '', name = ''
  let afterCR = false
  const data: string[] = []
  for (;;) {
    const { done, value } = await reader.read()
    signal.throwIfAborted()
    bytes += value?.byteLength ?? 0
    if (bytes > maxStreamBytes) incomplete()
    const chunk = decoder.decode(value, { stream: !done })
    // Flush a final event even when the server closes without a blank line.
    const text = done ? chunk + '\n\n' : chunk
    let start = afterCR && text.startsWith('\n') ? 1 : 0
    if (text) afterCR = text.endsWith('\r')
    for (const match of text.matchAll(/\r\n?|\n/g)) {
      if (match.index! < start) continue
      line += text.slice(start, match.index)
      start = match.index! + match[0].length
      chars += line.length + 1
      if (chars > maxEventChars) incomplete()
      if (!line) {
        if (data.length) yield { name, data: data.join('\n') }
        data.length = chars = 0
        name = ''
      } else if (line.startsWith('event:')) {
        name = line.slice(6).trim()
      } else if (line === 'data' || line.startsWith('data:')) {
        data.push(line.slice(5).replace(/^ /, ''))
      }
      line = ''
    }
    line += text.slice(start)
    if (chars + line.length > maxEventChars) incomplete()
    if (done) return
  }
}

export async function readMediaResponseStream(
  response: Response, signal: AbortSignal, onDelta?: (delta: string) => void
): Promise<MediaResponse> {
  if (!response.body || response.body.locked) {
    signal.throwIfAborted()
    incomplete()
  }
  const reader = response.body.getReader()
  // Cancellation must also interrupt a pending read when the source doesn't observe the fetch signal.
  const stop = () => { void reader.cancel().catch(() => { /* An errored stream is already closed. */ }) }
  signal.addEventListener('abort', stop, { once: true })
  const items = new Map<number, Map<number, string> | Message>()
  try {
    if (signal.aborted) {
      stop()
      signal.throwIfAborted()
    }
    if (response.headers.get('content-type')?.split(';', 1)[0].trim().toLowerCase() !== 'text/event-stream') incomplete()
    for await (const event of events(reader, signal)) {
      signal.throwIfAborted()
      if (event.data.trim() === '[DONE]') incomplete()
      const payload = record(JSON.parse(event.data))
      const type = payload.type ?? event.name
      if (typeof type !== 'string' || !type || payload.error != null ||
          (event.name && event.name !== 'message' && event.name !== type)) incomplete()
      switch (type) {
        case 'response.failed': case 'response.incomplete': case 'response.cancelled': case 'response.canceled':
        case 'response.error': case 'error':
          return incomplete()
        case 'response.output_text.delta': {
          if (typeof payload.delta !== 'string') incomplete()
          const slot = index(payload.output_index), part = index(payload.content_index)
          const parts = items.get(slot) ?? new Map<number, string>()
          if (!(parts instanceof Map)) incomplete()
          parts.set(part, (parts.get(part) ?? '') + payload.delta)
          items.set(slot, parts)
          onDelta?.(payload.delta)
          signal.throwIfAborted()
          break
        }
        case 'response.output_item.done': {
          const item = message(payload.item)
          if (item) items.set(index(payload.output_index), item)
          break
        }
        case 'response.completed': {
          const body = record(payload.response)
          if (body.status !== 'completed' || body.error != null || body.incomplete_details != null ||
              !Array.isArray(body.output)) incomplete()
          // A complete snapshot supersedes previews. Some gateways send an empty output array.
          const output: Message[] = body.output.length
            ? body.output.map(message).filter((item): item is Message => !!item)
            : ordered(items).map(item => item instanceof Map
              ? { type: 'message', content: ordered(item).map(text => ({ type: 'output_text', text })) }
              : item)
          if (!output.some(item => item.content.some(part => part.text.trim()))) incomplete()
          return { status: 'completed', output }
        }
      }
    }
    return incomplete()
  } catch {
    signal.throwIfAborted()
    // Native stream, UTF-8 and JSON errors can contain fragments of a private response.
    return incomplete()
  } finally {
    signal.removeEventListener('abort', stop)
    if (!signal.aborted) stop()
    reader.releaseLock()
  }
}
