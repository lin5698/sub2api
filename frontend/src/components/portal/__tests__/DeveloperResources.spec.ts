import { afterEach, expect, it, vi } from 'vitest'
import { enableAutoUnmount, flushPromises, mount, RouterLinkStub } from '@vue/test-utils'
import DeveloperResources from '../DeveloperResources.vue'

vi.mock('@/components/modelPlaza/PlazaGroupSection.vue', () => ({ default: { template: '<div />' } }))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))
vi.mock('@/stores', () => ({
  useAppStore: () => ({ apiBaseUrl: 'https://example.org' }),
  useAuthStore: () => ({ isAuthenticated: true })
}))
vi.mock('@/utils/featureFlags', () => ({
  FeatureFlags: { modelPlaza: {}, channelMonitor: {} },
  isFeatureFlagEnabled: () => true
}))
vi.mock('@/api/modelPlaza', () => ({
  getModelPlaza: async () => ({
    groups: [{ name: 'Group', models: [{ name: 'Example', platform: 'openai', pricing: { billing_mode: 'token' } }] }]
  })
}))

enableAutoUnmount(afterEach)

it.each(['.flow', '.studio'])('keeps light text on the fixed dark %s background across themes', async selector => {
  const wrapper = mount(DeveloperResources, {
    props: { paused: true },
    global: { stubs: { RouterLink: RouterLinkStub } }
  })
  await flushPromises()
  const panel = wrapper.get(selector)
  // Tailwind white maps to the theme surface, which turns dark in night mode.
  expect(panel.classes()).toContain('text-on-signal')
  expect(panel.classes()).not.toContain('text-white')
})
