import { afterEach, describe, expect, it, vi } from 'vitest'
import { AudioSample, AudioSampleSource, BufferTarget, Input, type InputAudioTrack, type InputVideoTrack, MovOutputFormat, Output } from 'mediabunny'
import { checkMP4Audio, openLocalVideo } from '../videoReader'

// A real PCM/MOV track exercises the demuxer, selection, resampling, and WAV encoder.
// Only the unrelated video metadata and jsdom's missing Blob.arrayBuffer need stand-ins.
async function openPCM(samples: Int16Array, sampleRate = 16000, timestamp = 0) {
  const target = new BufferTarget()
  const output = new Output({ format: new MovOutputFormat(), target })
  const source = new AudioSampleSource({ codec: 'pcm-s16' })
  output.addAudioTrack(source)
  await output.start()
  const chunk = new AudioSample({ data: samples, format: 's16', numberOfChannels: 1, sampleRate, timestamp })
  await source.add(chunk)
  chunk.close()
  await output.finalize()
  const data = target.buffer!
  const file = new File([data], 'test.mov')
  const slice = file.slice.bind(file)
  vi.spyOn(file, 'slice').mockImplementation((start, end) => Object.assign(slice(start, end), {
    arrayBuffer: async () => data.slice(start ?? 0, end)
  }))
  vi.spyOn(Input.prototype, 'getPrimaryVideoTrack').mockResolvedValueOnce({
    getDisplayWidth: async () => 640, getDisplayHeight: async () => 360,
    computeDuration: async () => 4, canDecode: async () => true
  } as InputVideoTrack)
  return openLocalVideo(file, new AbortController().signal)
}

function pcm(uri: string) {
  expect(uri.startsWith('data:audio/wav;base64,')).toBe(true)
  const bytes = Uint8Array.from(atob(uri.split(',')[1]), c => c.charCodeAt(0))
  const header = new DataView(bytes.buffer)
  expect(String.fromCharCode(...bytes.slice(0, 4))).toBe('RIFF')
  expect(header.getUint32(4, true)).toBe(bytes.length - 8)
  expect(header.getUint16(22, true)).toBe(1)
  expect(header.getUint32(24, true)).toBe(16000)
  expect(header.getUint16(34, true)).toBe(16)
  expect(header.getUint32(40, true)).toBe(bytes.length - 44)
  return new Int16Array(bytes.buffer, 44)
}

afterEach(() => vi.restoreAllMocks())

describe('whole MP4 audio check', () => {
  const file = new File(['mock'], 'sample.mp4')

  it('checks only the track metadata and closes the input without requiring a local decoder', async () => {
    const canDecode = vi.fn()
    vi.spyOn(Input.prototype, 'getPrimaryAudioTrack').mockResolvedValueOnce({ canDecode } as unknown as InputAudioTrack)
    const close = vi.spyOn(Input.prototype, 'dispose')
    await checkMP4Audio(file, new AbortController().signal)
    expect(canDecode).not.toHaveBeenCalled()
    expect(close).toHaveBeenCalledOnce()
  })

  it('rejects missing audio and invalid containers and releases both readers', async () => {
    vi.spyOn(Input.prototype, 'getPrimaryAudioTrack').mockResolvedValueOnce(null).mockRejectedValueOnce(new Error('bad container'))
    const close = vi.spyOn(Input.prototype, 'dispose')
    await expect(checkMP4Audio(file, new AbortController().signal)).rejects.toMatchObject({ code: 'noAudio' })
    await expect(checkMP4Audio(file, new AbortController().signal)).rejects.toMatchObject({ code: 'decode' })
    expect(close).toHaveBeenCalledTimes(2)
  })

  it('preserves the cancellation reason during the metadata read', async () => {
    const controller = new AbortController()
    vi.spyOn(Input.prototype, 'getPrimaryAudioTrack').mockImplementationOnce(async () => {
      controller.abort()
      throw new Error('disposed')
    })
    const close = vi.spyOn(Input.prototype, 'dispose')
    await expect(checkMP4Audio(file, controller.signal)).rejects.toBe(controller.signal.reason)
    expect(close).toHaveBeenCalledOnce()
  })
})

describe('local audio selection', () => {
  it('keeps samples in [start, end) even when the bounds fall between sample times', async () => {
    const data = new Int16Array(48000)
    data[16000] = 9000
    data[16001] = 1000
    data[32000] = 2000
    data[32001] = 8000
    const reader = await openPCM(data)
    try {
      const selected = pcm(await reader.audio(1.00001, 2.00001))
      expect(selected).toHaveLength(16000)
      expect(selected[0]).toBe(1000)
      expect(selected[15999]).toBe(2000)
    } finally { reader.close() }
  })

  it('keeps leading and trailing silence at the original offsets after resampling', async () => {
    const reader = await openPCM(new Int16Array(48000).fill(2000), 48000, 1)
    try {
      const selected = pcm(await reader.audio(0.5, 2.5))
      expect(selected).toHaveLength(32000)
      expect(selected.findIndex(n => n !== 0)).toBe(8000)
      expect(selected[23999]).toBe(2000)
      expect(selected.subarray(24000).every(n => n === 0)).toBe(true)
    } finally { reader.close() }
  })

  it('keeps an exact millisecond boundary even when multiplication rounds upward', async () => {
    const data = new Int16Array(48000)
    data[32112] = 3000 // 2.007 s, exactly on the grid
    const reader = await openPCM(data)
    try {
      expect(pcm(await reader.audio(2.007, 2.507))[0]).toBe(3000)
      expect(pcm(await reader.audio(1.50001, 2.007)).every(n => n === 0)).toBe(true)
    } finally { reader.close() }
  })

  it('rounds the selected duration once after converting a 44.1 kHz track', async () => {
    const reader = await openPCM(new Int16Array(88200).fill(2000), 44100)
    try {
      const selected = pcm(await reader.audio(0.10003, 1.10005))
      expect(selected).toHaveLength(16000)
      expect(selected[0]).toBe(2000)
      expect(selected[15999]).toBe(2000)
    } finally { reader.close() }
  })

  it('reports an empty intersection with a delayed track as noAudio', async () => {
    const reader = await openPCM(new Int16Array(16000), 16000, 1)
    try {
      await expect(reader.audio(0, 0.8)).rejects.toMatchObject({ code: 'noAudio' })
      await expect(reader.audio(2.1, 3)).rejects.toMatchObject({ code: 'noAudio' })
    } finally { reader.close() }
  })
})
