/*!
 * Mediabunny 1.66.8, copyright 2026-present Vanilagy and contributors.
 * MPL 2.0 https://mozilla.org/MPL/2.0/
 * Source https://registry.npmjs.org/mediabunny/-/mediabunny-1.66.8.tgz
 */
import {
  AudioSample, AudioSampleSink, AudioSampleSource, BlobSource, BufferTarget, CanvasSink, Input,
  type InputAudioTrack, MP4, Output, QTFF, WEBM, WavOutputFormat
} from 'mediabunny'
import { LocalVideoError, readMediaDataURL, type LocalFrame } from './localVideo'

const wavRate = 16000

// Compare in seconds so e.g. 2.007 * 16000 = 32112.000000000004 still selects frame 32112.
function firstFrameAtOrAfter(time: number, rate: number) {
  const frame = Math.floor(time * rate)
  return frame / rate < time ? frame + 1 : frame
}

async function readAudio(track: InputAudioTrack, start: number, end: number, signal: AbortSignal) {
  signal.throwIfAborted()
  const target = new BufferTarget()
  const output = new Output({ format: new WavOutputFormat(), target })
  const length = Math.round((end - start) * wavRate)
  let remaining = length
  const writer = new AudioSampleSource({
    codec: 'pcm-s16',
    transform: {
      sampleRate: wavRate, numberOfChannels: 1,
      // The final source frame can span the last fractional output frame.
      process(sample) {
        const take = Math.min(remaining, sample.numberOfFrames)
        remaining -= take
        return take === 0 ? null : take === sample.numberOfFrames ? sample : sample.trim(0, take)
      }
    }
  })
  output.addAudioTrack(writer)
  let cursor = 0
  let rate = 0
  let channels = 0

  // WAV has no presentation timestamps. Preserve gaps explicitly, in bounded chunks.
  async function padTo(frame: number) {
    while (cursor < frame) {
      signal.throwIfAborted()
      const count = Math.min(frame - cursor, rate)
      const silence = new AudioSample({
        data: new Int16Array(count * channels), format: 's16', sampleRate: rate,
        numberOfChannels: channels, timestamp: cursor / rate
      })
      try { await writer.add(silence) } finally { silence.close() }
      cursor += count
    }
  }

  try {
    await output.start()
    for await (const sample of new AudioSampleSink(track).samples(start, end)) {
      try {
        signal.throwIfAborted()
        if (rate && (sample.sampleRate !== rate || sample.numberOfChannels !== channels)) {
          throw new LocalVideoError('decode')
        }
        rate = sample.sampleRate
        channels = sample.numberOfChannels
        // Decoded timestamps are on the source sample grid. Ceil both bounds so that
        // neither the frame preceding start nor the frame at end enters the resampler.
        const position = Math.round(sample.timestamp * rate)
        const offset = position - firstFrameAtOrAfter(start, rate)
        const from = Math.max(0, cursor - offset)
        const until = Math.min(sample.numberOfFrames, firstFrameAtOrAfter(end, rate) - position)
        if (from >= until) continue
        await padTo(offset)
        const part = from > 0 || until !== sample.numberOfFrames ? sample.trim(from, until) : sample
        try {
          part.setTimestamp(cursor / rate)
          await writer.add(part)
          cursor += part.numberOfFrames
        } finally { if (part !== sample) part.close() }
      } finally { sample.close() }
    }
    signal.throwIfAborted()
    if (!cursor) throw new LocalVideoError('noAudio')
    await padTo(Math.ceil(length * rate / wavRate))
    await output.finalize()
    if (!target.buffer || remaining) throw new LocalVideoError('decode')
    return readMediaDataURL(new Blob([target.buffer], { type: 'audio/wav' }), signal)
  } catch (error) {
    if (output.state !== 'finalized') await output.cancel()
    signal.throwIfAborted()
    throw error
  }
}

function videoInput(file: File, signal: AbortSignal, formats = [MP4, QTFF, WEBM]) {
  signal.throwIfAborted()
  const input = new Input({ source: new BlobSource(file), formats })
  const close = () => {
    if (input.disposed) return
    signal.removeEventListener('abort', close)
    input.dispose()
  }
  signal.addEventListener('abort', close, { once: true })
  return { input, close }
}

// Whole-file listening needs an audio track but no local codec support.
export async function checkMP4Audio(file: File, signal: AbortSignal) {
  const { input, close } = videoInput(file, signal, [MP4])
  try {
    const audio = await input.getPrimaryAudioTrack()
    signal.throwIfAborted()
    if (!audio) throw new LocalVideoError('noAudio')
  } catch (error) {
    signal.throwIfAborted()
    if (error instanceof LocalVideoError) throw error
    throw new LocalVideoError('decode', error)
  } finally { close() }
}

// Keep the original file in a BlobSource. Only the chosen track range and a bounded
// number of scaled frames ever become inline request data.
export async function openLocalVideo(file: File, signal: AbortSignal) {
  const { input, close } = videoInput(file, signal)
  try {
    const video = await input.getPrimaryVideoTrack()
    if (!video) throw new LocalVideoError('noFrames')
    const audio = await input.getPrimaryAudioTrack()
    if (!audio) throw new LocalVideoError('noAudio')
    const [width, height, duration, videoOK, audioOK] = await Promise.all([
      video.getDisplayWidth(), video.getDisplayHeight(), video.computeDuration(), video.canDecode(), audio.canDecode()
    ])
    if (!videoOK || !audioOK || !Number.isFinite(duration) || duration <= 0 || !width || !height) {
      throw new LocalVideoError('decode')
    }
    signal.throwIfAborted()
    return {
      duration, width, height, close,
      audio: (start: number, end: number) => readAudio(audio, start, end, signal),
      async frames(start: number, end: number, count: number) {
        const scale = Math.min(1, 960 / Math.max(width, height))
        const sink = new CanvasSink(video, {
          width: Math.max(1, Math.round(width * scale)), height: Math.max(1, Math.round(height * scale)),
          fit: 'contain', poolSize: 1
        })
        const times = Array.from({ length: count }, (_, i) => start + (i + 0.5) * (end - start) / count)
        const frames: LocalFrame[] = []
        for await (const frame of sink.canvasesAtTimestamps(times)) {
          signal.throwIfAborted()
          // A seek can return the preceding frame. Respect the selected interval even for variable-frame-rate video.
          if (!frame || frame.timestamp < start || frame.timestamp >= end || frame.timestamp === frames[frames.length - 1]?.timestamp) continue
          const url = 'toDataURL' in frame.canvas
            ? frame.canvas.toDataURL('image/jpeg', 0.84)
            : await readMediaDataURL(await frame.canvas.convertToBlob({ type: 'image/jpeg', quality: 0.84 }), signal)
          if (!url.startsWith('data:image/jpeg;base64,')) throw new LocalVideoError('decode')
          frames.push({ timestamp: frame.timestamp, url })
        }
        if (!frames.length) throw new LocalVideoError('noFrames')
        return frames
      }
    }
  } catch (error) {
    close()
    signal.throwIfAborted()
    if (error instanceof LocalVideoError) throw error
    throw new LocalVideoError('decode', error)
  }
}
