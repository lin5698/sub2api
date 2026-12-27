import { apiClient } from './client'

export type LocalCaptchaAction = 'login' | 'register' | 'send_code' | 'forgot_password'
  | 'oauth_start' | 'passkey_login' | 'oauth_send_code' | 'oauth_register'
export type LocalCaptchaKind = 'slide' | 'click' | 'rotate'
export type LocalCaptchaInput = 'pointer' | 'touch' | 'keyboard' | 'mixed' | 'unknown'
export interface LocalCaptchaContext {
  action: LocalCaptchaAction
  target: string
}
export interface LocalCaptchaPoint { x: number; y: number }
export interface LocalCaptchaSample extends LocalCaptchaPoint { t: number }
export interface LocalCaptchaEnvironment {
  platform: 'desktop' | 'mobile' | 'unknown'
  language: string
  max_touch_points: number
  timezone_offset: number
}
export interface LocalCaptchaSubmission {
  answer: { x: number } | { angle: number } | { points: LocalCaptchaPoint[] }
  input: LocalCaptchaInput
  trace: LocalCaptchaSample[]
}
export interface LocalCaptchaRequest { id: string; expires_in: number }
export type LocalCaptchaPuzzle = LocalCaptchaRequest & { image: string } & (
  | { kind: 'slide'; piece: string; piece_size: number; piece_y: number }
  | { kind: 'rotate'; piece: string; piece_size: number }
  | { kind: 'click'; fragments: string[] }
)
interface Proof { token: string; expires_in: number }
type Review = ({ status: 'pending' | 'rejected' } & { expires_in: number }) | ({ status: 'approved' } & Proof)

// Keep the device summary coarse. Never transmit the browser UA or a persistent identifier.
function environment(): LocalCaptchaEnvironment {
  const touch = navigator.maxTouchPoints || 0
  const mobile = touch > 0 && window.matchMedia?.('(pointer: coarse)').matches
  return {
    platform: mobile ? 'mobile' : window.matchMedia?.('(pointer: fine)').matches ? 'desktop' : 'unknown',
    language: navigator.language,
    max_touch_points: touch,
    timezone_offset: new Date().getTimezoneOffset()
  }
}

function isInlinePhoto(url: string) {
  return typeof url === 'string' && /^data:image\/(?:jpeg|png|webp);base64,/i.test(url)
}

const endpoint = '/auth/local-captcha'
export const localCaptchaAPI = {
  async challenge(context: LocalCaptchaContext, kind: LocalCaptchaKind, signal: AbortSignal) {
    const { data } = await apiClient.post<LocalCaptchaPuzzle | Proof>(
      endpoint + '/challenge', { ...context, kind, environment: environment() }, { signal }
    )
    if ('token' in data) return data
    // Only use self-contained image payloads. A malformed response must never load a remote image.
    if (!data.id || data.kind !== kind || !isInlinePhoto(data.image) || (data.kind === 'click'
      ? data.fragments?.length !== 3 || !data.fragments.every(isInlinePhoto)
      : !isInlinePhoto(data.piece) || !(data.piece_size > 0 && data.piece_size <= 200)
        || (data.kind === 'slide' && !(data.piece_y >= 0 && data.piece_y + data.piece_size <= 200)))) {
      throw new Error('Invalid local captcha image')
    }
    return data
  },
  async verify(context: LocalCaptchaContext, id: string, submission: LocalCaptchaSubmission, signal: AbortSignal) {
    const { data } = await apiClient.post<Proof>(
      endpoint + '/verify', { ...context, id, ...submission, environment: environment() }, { signal }
    )
    return data
  },
  async requestAssistance(context: LocalCaptchaContext, signal: AbortSignal) {
    const { data } = await apiClient.post<LocalCaptchaRequest>(endpoint + '/assistance', context, { signal })
    return data
  },
  async checkAssistance(context: LocalCaptchaContext, id: string, signal: AbortSignal) {
    const { data } = await apiClient.post<Review>(endpoint + '/assistance/status', { ...context, id }, { signal })
    return data
  }
}
