import { extractApiErrorCode } from '@/utils/apiError'

// The proof may expire between completing the challenge and submitting the form.
export function localCaptchaErrorMessage(error: unknown, t: (key: string) => string): string {
  switch (extractApiErrorCode(error)) {
    case 'LOCAL_CAPTCHA_EXPIRED': return t('localCaptcha.expired')
    case 'LOCAL_CAPTCHA_INVALID': return t('localCaptcha.invalid')
    case 'LOCAL_CAPTCHA_LIMIT': return t('localCaptcha.limited')
    case 'LOCAL_CAPTCHA_UNAVAILABLE': return t('localCaptcha.unavailable')
    default: return ''
  }
}
