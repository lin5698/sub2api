import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { describe, expect, it } from 'vitest'

const frontendRoot = resolve(__dirname, '../../../..')
const stripeConsumers = [
  'src/views/user/StripePaymentView.vue',
  'src/views/user/StripePopupView.vue',
  'src/components/payment/StripePaymentInline.vue',
]

function readFrontendFile(path: string): string {
  return readFileSync(resolve(frontendRoot, path), 'utf8')
}

describe('Stripe lazy-loading contract', () => {
  it.each(stripeConsumers)('%s uses the side-effect-free Stripe loader', (path) => {
    const source = readFrontendFile(path)

    expect(source).toContain("await import('@stripe/stripe-js/pure')")
    expect(source).not.toMatch(/await import\(['"]@stripe\/stripe-js['"]\)/)
  })
})

describe('Page-specific SDKs stay out of the shared vendor chunk', () => {
  it.each([
    ['/@stripe/stripe-js/', 'vendor-stripe'],
    ['/@airwallex/components-sdk/', 'vendor-airwallex'],
    ['/mediabunny/', 'vendor-media-reader'],
  ])('loads %s only on demand', (path, chunk) => {
    const viteConfig = readFrontendFile('vite.config.ts')
    const rule = viteConfig.indexOf("id.includes('" + path + "')")
    const miscFallback = viteConfig.indexOf("return 'vendor-misc'")

    expect(rule).toBeGreaterThan(-1)
    expect(rule).toBeLessThan(miscFallback)
    expect(viteConfig.slice(rule, miscFallback)).toContain("return '" + chunk + "'")
  })
})
