export type LocalMode = 'local_av' | 'local_seek'
export type LocalRange = { start: number; end: number }
export type LocalFrame = { timestamp: number; url: string }
export type LocalProgress = 'audio' | 'locating' | 'frames' | 'answering'
export type LocalAnalysis = LocalRange & { timestamps: number[]; rounds: 1 | 2 }
export const maxLocalSeconds = 600

export class LocalVideoError extends Error {
  constructor(readonly code: 'decode' | 'noAudio' | 'noFrames' | 'range' | 'tool' | 'incomplete', readonly cause?: unknown) {
    super(code)
  }
}

export function isLocalMode(mode?: string): mode is LocalMode {
  return mode === 'local_av' || mode === 'local_seek'
}

export function validLocalRange({ start, end }: LocalRange, duration: number) {
  // Avoid rejecting an exact 100 ms selection such as [7.9, 8) after floating-point subtraction.
  const seconds = Math.round((end - start) * 1e9) / 1e9
  return Number.isFinite(start) && Number.isFinite(end) && start >= 0 && end <= duration &&
    seconds >= 0.1 && seconds <= maxLocalSeconds
}

export function readMediaDataURL(blob: Blob, signal: AbortSignal): Promise<string> {
  signal.throwIfAborted()
  return new Promise((resolve, reject) => {
    const reader = new FileReader()
    const cancel = () => reader.abort()
    reader.onloadend = () => {
      signal.removeEventListener('abort', cancel)
      if (signal.aborted) reject(signal.reason)
      else if (typeof reader.result === 'string') resolve(reader.result)
      else reject(new LocalVideoError('decode', reader.error))
    }
    signal.addEventListener('abort', cancel, { once: true })
    reader.readAsDataURL(blob)
  })
}
