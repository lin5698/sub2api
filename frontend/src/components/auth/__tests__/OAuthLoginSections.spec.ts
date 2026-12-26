import { mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import LinuxDoOAuthSection from '@/components/auth/LinuxDoOAuthSection.vue'
import DingTalkOAuthSection from '@/components/auth/DingTalkOAuthSection.vue'
import OidcOAuthSection from '@/components/auth/OidcOAuthSection.vue'

const routeState = vi.hoisted(() => ({
  query: {} as Record<string, unknown>
}))

vi.mock('vue-router', () => ({
  useRoute: () => routeState
}))

vi.mock('vue-i18n', () => ({
  useI18n: () => ({
    t: (key: string) => key
  })
}))

describe('OAuth login sections', () => {
  beforeEach(() => {
    routeState.query = { redirect: '/billing?plan=pro', aff: 'AFF123' }
    window.localStorage.clear()
    window.sessionStorage.clear()
  })

  it.each([
    ['linuxdo', LinuxDoOAuthSection],
    ['dingtalk', DingTalkOAuthSection],
    ['oidc', OidcOAuthSection]
  ] as const)('emits a %s start request from the original button', async (provider, component) => {
    const originalHref = window.location.href
    const wrapper = mount(component, { props: { affCode: ' AFF456 ' } })

    await wrapper.get('button').trigger('click')

    expect(wrapper.emitted('start')?.[0]?.[0]).toEqual({
      provider,
      params: {
        redirect: '/billing?plan=pro',
        ...(provider === 'dingtalk' ? {} : { aff_code: 'AFF456' })
      }
    })
    expect(window.sessionStorage.getItem('oauth_aff_code')).toBe('AFF456')
    expect(window.location.href).toBe(originalHref)
  })

  it.each([
    ['linuxdo', LinuxDoOAuthSection],
    ['oidc', OidcOAuthSection]
  ] as const)('keeps the %s referral for both direct and pending signup without forwarding unrelated query fields', async (provider, component) => {
    routeState.query = { aff_code: ' LINK123 ', intent: 'bind_current_user' }
    const wrapper = mount(component)
    await wrapper.get('button').trigger('click')

    expect(wrapper.emitted('start')?.[0]?.[0]).toEqual({
      provider,
      params: { redirect: '/dashboard', aff_code: 'LINK123' }
    })
    expect(window.sessionStorage.getItem('oauth_aff_code')).toBe('LINK123')
  })

  it.each([
    ['linuxdo', LinuxDoOAuthSection],
    ['oidc', OidcOAuthSection]
  ] as const)('omits empty referrals from %s login and clears a stale pending code', async (provider, component) => {
    routeState.query = { aff: ' ' }
    window.sessionStorage.setItem('oauth_aff_code', 'OLD123')
    const wrapper = mount(component)
    await wrapper.get('button').trigger('click')

    expect(wrapper.emitted('start')?.[0]?.[0]).toEqual({ provider, params: { redirect: '/dashboard' } })
    expect(window.sessionStorage.getItem('oauth_aff_code')).toBeNull()
  })

  it('includes a trimmed promo code in the LinuxDo OAuth request', async () => {
    const wrapper = mount(LinuxDoOAuthSection, {
      props: {
        affCode: 'AFF456',
        promoCode: ' PROMO789 '
      }
    })

    await wrapper.get('button').trigger('click')

    expect(wrapper.emitted('start')?.[0]?.[0]).toEqual({
      provider: 'linuxdo',
      params: {
        redirect: '/billing?plan=pro',
        aff_code: 'AFF456',
        promo_code: 'PROMO789'
      }
    })
  })
})
