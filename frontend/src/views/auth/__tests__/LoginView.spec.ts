import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import LoginView from '@/views/auth/LoginView.vue'

const { getPublicSettingsMock, pushMock, login, login2FA, get } = vi.hoisted(() => ({
  getPublicSettingsMock: vi.fn(),
  login: vi.fn(),
  login2FA: vi.fn(),
  get: vi.fn(),
  pushMock: vi.fn()
}))

vi.mock('@/api/client', () => ({ apiClient: { get } }))

const publicSettings = {
  registration_enabled: true,
  turnstile_enabled: false,
  turnstile_site_key: '',
  tencent_captcha_enabled: false,
  tencent_captcha_app_id: '',
  aliyun_captcha_enabled: false,
  aliyun_captcha_scene_id: '',
  aliyun_captcha_prefix: '',
  linuxdo_oauth_enabled: false,
  dingtalk_oauth_enabled: false,
  wechat_oauth_enabled: false,
  backend_mode_enabled: false,
  oidc_oauth_enabled: false,
  oidc_oauth_provider_name: 'OIDC',
  github_oauth_enabled: false,
  google_oauth_enabled: false,
  password_reset_enabled: false,
  passkey_enabled: false,
  login_agreement_enabled: false,
  login_agreement_documents: []
}

vi.mock('vue-router', () => ({
  useRouter: () => ({
    push: pushMock,
    currentRoute: { value: { query: {} } }
  })
}))

vi.mock('vue-i18n', () => ({
  createI18n: () => ({
    global: {
      t: (key: string) => key
    }
  }),
  useI18n: () => ({
    t: (key: string) => key
  })
}))

vi.mock('@/stores', () => ({
  useAuthStore: () => ({
    login,
    loginWithPasskey: vi.fn(),
    login2FA
  }),
  useAppStore: () => ({
    showError: vi.fn(),
    showSuccess: vi.fn(),
    showWarning: vi.fn()
  })
}))

vi.mock('@/api/auth', () => ({
  buildOAuthLoginStartURL: vi.fn(),
  getPublicSettings: (...args: unknown[]) => getPublicSettingsMock(...args),
  isTotp2FARequired: (response?: { requires_2fa?: boolean }) => response?.requires_2fa === true,
  isWeChatWebOAuthEnabled: vi.fn(() => false),
  startOAuthLogin: vi.fn()
}))

function mountLogin() {
  return mount(LoginView, {
    global: {
      stubs: {
        AuthLayout: { template: '<div><slot /><slot name="footer" /></div>' },
        DingTalkOAuthSection: true,
        EmailOAuthButtons: true,
        Icon: true,
        LinuxDoOAuthSection: true,
        LoginAgreementPrompt: true,
        OidcOAuthSection: true,
        RouterLink: { template: '<a><slot /></a>' },
        TotpLoginModal: {
          template: '<button id="verify-otp" @click="$emit(\'verify\', \'123456\')">Verify</button>',
          methods: { setVerifying: vi.fn(), setError: vi.fn() }
        },
        TurnstileWidget: true,
        WechatOAuthSection: true,
        transition: false
      }
    }
  })
}

describe('LoginView registration entry', () => {
  beforeEach(() => {
    getPublicSettingsMock.mockReset()
    login.mockReset()
    login2FA.mockReset()
    get.mockReset().mockResolvedValue({ data: { enabled: true } })
    localStorage.clear()
    pushMock.mockReset()
    getPublicSettingsMock.mockResolvedValue(publicSettings)
  })

  it('waits for the first browser cookie even when the form is submitted with Enter', async () => {
    let finish!: () => void
    get.mockReturnValueOnce(new Promise(resolve => {
      finish = () => resolve({ data: { enabled: true } })
    }))
    const wrapper = mountLogin()
    await flushPromises()
    expect(wrapper.get('#email').attributes('disabled')).toBeDefined()
    await wrapper.get('form').trigger('submit')
    expect(login).not.toHaveBeenCalled()
    finish()
    await flushPromises()
    expect(wrapper.get('#email').attributes('disabled')).toBeUndefined()
  })

  it('keeps the normal browser identity guidance during login', async () => {
    login.mockRejectedValueOnce({ status: 403, reason: 'DEVICE_IDENTITY_REQUIRED' })
    const wrapper = mountLogin()
    await flushPromises()
    await wrapper.get('#email').setValue('member@example.com')
    await wrapper.get('#password').setValue('secret-123')
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(wrapper.get('[role="status"]').text()).toBe('deviceGuard.identity')
  })

  it('clears the password during review and never replays login when approved', async () => {
    login.mockRejectedValueOnce({ status: 403, reason: 'DEVICE_REVIEW_PENDING' })
    const wrapper = mountLogin()
    await flushPromises()
    await wrapper.get('#email').setValue('member@example.com')
    await wrapper.get('#password').setValue('secret-123')
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(wrapper.get('[role="status"]').text()).toContain('deviceGuard.pending')
    expect((wrapper.get('#password').element as HTMLInputElement).value).toBe('')

    get.mockRejectedValueOnce({ status: 503 })
    await wrapper.get('[role="status"] button').trigger('click')
    await flushPromises()
    expect(wrapper.text()).toContain('deviceGuard.checkFailed')
    get.mockResolvedValueOnce({ data: { status: 'approved' } })
    await wrapper.get('[role="status"] button').trigger('click')
    await flushPromises()
    expect(wrapper.text()).toContain('deviceGuard.approved')
    expect(wrapper.text()).not.toContain('deviceGuard.checkFailed')
    expect(login).toHaveBeenCalledTimes(1)
    expect(pushMock).not.toHaveBeenCalled()
  })

  it('keeps simultaneous reviews isolated to their own page even when another request is approved', async () => {
    const refA = 'a'.repeat(64)
    const refB = 'b'.repeat(64)
    const startReview = async (reviewRef: string, name: string) => {
      login.mockRejectedValueOnce({ status: 403, reason: 'DEVICE_REVIEW_PENDING', metadata: { review_ref: reviewRef } })
      const wrapper = mountLogin()
      await flushPromises()
      await wrapper.get('#email').setValue(name)
      await wrapper.get('#password').setValue('secret-123')
      await wrapper.get('form').trigger('submit')
      await flushPromises()
      expect(wrapper.text()).toContain('deviceGuard.check')
      return wrapper
    }
    const a = await startReview(refA, 'a@example.com')
    const b = await startReview(refB, 'b@example.com')
    get.mockImplementation((_url, config) => Promise.resolve({
      data: { status: config.params?.review_ref === refA ? 'pending' : 'approved', operation: 'login' }
    }))
    await b.get('[role="status"] button').trigger('click')
    await flushPromises()
    expect(b.text()).toContain('deviceGuard.approved')
    expect(get).toHaveBeenLastCalledWith('/auth/device-review', expect.objectContaining({ params: { review_ref: refB } }))
    await a.get('[role="status"] button').trigger('click')
    await flushPromises()
    expect(a.text()).toContain('deviceGuard.pending')
    expect(a.text()).not.toContain('deviceGuard.approved')
    expect(a.text()).not.toContain('deviceGuard.latestResult')
    expect(get).toHaveBeenLastCalledWith('/auth/device-review', expect.objectContaining({ params: { review_ref: refA } }))
    expect(login).toHaveBeenCalledTimes(2)
    expect(localStorage.length).toBe(0)
  })

  it('closes the final-factor form on a device review and requires a fresh login', async () => {
    login.mockResolvedValueOnce({ requires_2fa: true, temp_token: 'one-use' })
    login2FA.mockRejectedValueOnce({ status: 403, reason: 'DEVICE_REVIEW_PENDING' })
    const wrapper = mountLogin()
    await flushPromises()
    await wrapper.get('#email').setValue('member@example.com')
    await wrapper.get('#password').setValue('secret-123')
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    await wrapper.get('#verify-otp').trigger('click')
    await flushPromises()
    expect(login2FA).toHaveBeenCalledWith('one-use', '123456')
    expect(wrapper.find('#verify-otp').exists()).toBe(false)
    expect((wrapper.get('#password').element as HTMLInputElement).value).toBe('')
    expect(wrapper.text()).toContain('deviceGuard.pending')
    expect(pushMock).not.toHaveBeenCalled()
  })

  it('skips device initialization when there is already an authenticated session', async () => {
    localStorage.setItem('auth_token', 'existing-session')
    const wrapper = mountLogin()
    await flushPromises()
    expect(wrapper.text()).not.toContain('deviceGuard.latest')
    expect(get).not.toHaveBeenCalled()
  })

  it('can check a prior review after reopening the page and does not request it by default', async () => {
    const wrapper = mountLogin()
    await flushPromises()
    expect(get).toHaveBeenCalledTimes(1)
    expect(wrapper.text()).toContain('deviceGuard.latest')
    get.mockResolvedValueOnce({ data: { status: 'approved', operation: 'register', expires_at: '2026-12-27T01:58:30Z' } })
    await wrapper.get('[role="status"] button').trigger('click')
    await flushPromises()
    expect(wrapper.text()).toContain('deviceGuard.validUntil')
    expect(wrapper.text()).toContain('deviceGuard.latestResult')
    expect(wrapper.text()).toContain('deviceGuard.register')
    expect(get.mock.calls.at(-1)?.[1]).not.toHaveProperty('params')
    expect(login).not.toHaveBeenCalled()
  })

  it('offers retry on initialization failure without disabling normal sign-in', async () => {
    get.mockRejectedValueOnce({ status: 503 })
    const wrapper = mountLogin()
    await flushPromises()
    expect(wrapper.text()).toContain('deviceGuard.connection')
    expect(wrapper.get('#password').attributes('disabled')).toBeUndefined()
    await wrapper.get('[role="status"] button').trigger('click')
    await flushPromises()
    expect(wrapper.text()).not.toContain('deviceGuard.connection')
    expect(get).toHaveBeenCalledTimes(2)
  })

  it('shows the registration entry when registration is enabled', async () => {
    const wrapper = mountLogin()
    await flushPromises()

    expect(wrapper.text()).toContain('auth.signUp')
  })

  it('hides the registration entry when registration is disabled', async () => {
    getPublicSettingsMock.mockResolvedValueOnce({
      ...publicSettings,
      registration_enabled: false
    })

    const wrapper = mountLogin()
    await flushPromises()

    expect(wrapper.text()).not.toContain('auth.signUp')
  })
})
