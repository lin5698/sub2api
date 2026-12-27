import { computed, onBeforeUnmount, ref, shallowRef } from 'vue'
import {
  localCaptchaAPI, type LocalCaptchaContext, type LocalCaptchaKind,
  type LocalCaptchaPuzzle, type LocalCaptchaSubmission
} from '@/api/localCaptcha'

type Mode = LocalCaptchaKind | 'assist'
type Phase = 'loading' | 'ready' | 'submitting' | 'waiting' | 'error'
type Issue = 'invalid' | 'expired' | 'limited' | 'unavailable' | 'rejected' | 'imageError'

function issueFor(error: unknown): Issue {
  const response = error as { reason?: string; status?: number } | null
  if (response?.reason === 'LOCAL_CAPTCHA_EXPIRED') return 'expired'
  if (response?.reason === 'LOCAL_CAPTCHA_INVALID') return 'invalid'
  if (response?.reason === 'LOCAL_CAPTCHA_LIMIT' || response?.status === 429) return 'limited'
  return 'unavailable'
}

export function useLocalCaptcha() {
  const visible = ref(false)
  const mode = ref<Mode>('slide')
  const phase = ref<Phase>('loading')
  const puzzle = shallowRef<LocalCaptchaPuzzle>()
  const issue = ref<Issue>()
  const reviewID = ref('')
  const checking = ref(false)
  const seconds = ref(0)
  const remaining = computed(() => Math.floor(seconds.value / 60) + ':' + String(seconds.value % 60).padStart(2, '0'))

  let session: { context: LocalCaptchaContext; resolve: (token: string | null) => void } | undefined
  let request: AbortController | undefined
  let revealTimer: number | undefined
  let clock: number | undefined
  let deadline = 0
  let nextCheck = 0

  function clearChallenge() {
    request?.abort()
    window.clearInterval(clock)
    document.removeEventListener('visibilitychange', tick)
    seconds.value = 0
    checking.value = false
    reviewID.value = ''
    puzzle.value = undefined
  }

  function finish(token: string | null) {
    window.clearTimeout(revealTimer)
    clearChallenge()
    visible.value = false
    session?.resolve(token)
    session = undefined
  }

  function reset() { finish(null) }
  onBeforeUnmount(reset)

  function fail(reason: Issue) {
    clearChallenge()
    issue.value = reason
    phase.value = 'error'
    visible.value = true
  }

  function accept(proof: {token: string; expires_in: number}) {
    if (!proof.token?.trim() || !(proof.expires_in > 0)) return fail('unavailable')
    finish(proof.token)
  }

  function tick() {
    seconds.value = Math.max(0, Math.ceil((deadline - Date.now()) / 1000))
    if (!seconds.value) return fail('expired')
    if (reviewID.value && !document.hidden && Date.now() >= nextCheck) void checkReview()
  }

  function startClock(ttl: number) {
    if (!Number.isFinite(ttl) || ttl <= 0) return fail('expired')
    deadline = Date.now() + Math.min(ttl, mode.value === 'assist' ? 900 : 180) * 1000
    nextCheck = Date.now() + 5000
    clock = window.setInterval(tick, 1000)
    document.addEventListener('visibilitychange', tick)
    tick()
  }

  async function load(kind: Mode, notice?: Issue) {
    if (!session) return
    clearChallenge()
    mode.value = kind
    issue.value = notice
    phase.value = 'loading'
    request = new AbortController()
    const { signal } = request
    try {
      if (kind === 'assist') {
        const review = await localCaptchaAPI.requestAssistance(session.context, signal)
        if (signal.aborted) return
        if (!review.id) return fail('unavailable')
        reviewID.value = review.id
        phase.value = 'waiting'
        startClock(review.expires_in)
      } else {
        const data = await localCaptchaAPI.challenge(session.context, kind, signal)
        if (signal.aborted) return
        if ('token' in data) return accept(data)
        puzzle.value = data
        phase.value = 'ready'
        startClock(data.expires_in)
      }
      visible.value = true
    } catch (error) {
      if (!signal.aborted) fail(issueFor(error))
    }
  }

  function verify(context: LocalCaptchaContext) {
    // Never let two form submissions consume the same proof.
    if (session) return Promise.resolve(null)
    return new Promise<string | null>((resolve) => {
      session = { context, resolve }
      // A quick adaptive approval should not open and immediately dismiss a dialog.
      revealTimer = window.setTimeout(() => { visible.value = true }, 250)
      void load('slide')
    })
  }

  async function submit(submission: LocalCaptchaSubmission) {
    if (!session || !request || !puzzle.value || phase.value !== 'ready') return
    if (Date.now() >= deadline) return fail('expired')
    const { signal } = request
    phase.value = 'submitting'
    issue.value = undefined
    try {
      const proof = await localCaptchaAPI.verify(session.context, puzzle.value.id, submission, signal)
      if (!signal.aborted) accept(proof)
    } catch (error) {
      if (signal.aborted) return
      const reason = issueFor(error)
      if (reason === 'invalid' || reason === 'expired') return load(mode.value, reason)
      fail(reason)
    }
  }

  async function checkReview() {
    if (!session || !request || !reviewID.value || checking.value) return
    if (Date.now() >= deadline) return fail('expired')
    const { signal } = request
    checking.value = true
    try {
      const review = await localCaptchaAPI.checkAssistance(session.context, reviewID.value, signal)
      if (signal.aborted) return
      if (review.status === 'approved') return accept(review)
      if (review.status === 'rejected') return fail('rejected')
      issue.value = undefined
      deadline = Math.min(deadline, Date.now() + review.expires_in * 1000)
      if (!(deadline > Date.now())) return fail('expired')
    } catch (error) {
      if (signal.aborted) return
      const reason = issueFor(error)
      if (reason === 'invalid' || reason === 'expired') return fail(reason)
      issue.value = reason
    } finally {
      if (!signal.aborted) {
        checking.value = false
        nextCheck = Date.now() + (issue.value ? 30000 : 5000)
      }
    }
  }

  return {
    visible, mode, phase, puzzle, issue, reviewID, checking, seconds, remaining,
    verify, reset, load, fail, submit, checkReview
  }
}
