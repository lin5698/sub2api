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
