import { describe, expect, it } from 'vitest'
import type { CustomMenuItem } from '@/types'
import { isNativePlazaAlias } from '../modelPlazaMenu'

const plaza: CustomMenuItem = {
  id: 'legacy', visibility: 'user', label: '模型广场', sort_order: 1, icon_svg: '', url: 'https://example.org/model-plaza'
}
const settings = { model_plaza_enabled: true }
const viewer = { isSimpleMode: false, isAdmin: false }
const site = new URL('https://www.example.org')

describe('native model plaza menu aliases', () => {
  it.each([
    ['https://www.example.org', 'https://example.org/model-plaza'],
    ['https://example.org', 'https://www.example.org/model-plaza?embedded=1'],
    ['https://example.org:8443', 'https://example.org:8443/model-plaza'],
    ['https://www.example.org', '/model-plaza?embedded=1']
  ])('merges the same plaza on %s and %s', (origin, url) => {
    expect(isNativePlazaAlias({ ...plaza, url }, settings, viewer, new URL(origin))).toBe(true)
  })

  it.each([
    'https://model.example.org/model-plaza', 'https://www.example.org.example.com/model-plaza',
    'https://www.www.example.org/model-plaza', 'https://example.org/model-plaza?embedded=1&foo=bar',
    'http://www.example.org/model-plaza', 'https://example.org:8443/model-plaza',
    'https://user@example.org/model-plaza', '/model-plaza?embedded=1&lang=en',
    '/model-plaza?embedded=0', '/model-plaza#docs', '/model-plaza/guide', 'md:guide', 'not a URL'
  ])('preserves custom destinations such as %s', (url) => {
    expect(isNativePlazaAlias({ ...plaza, url }, settings, viewer, site)).toBe(false)
  })

  it('preserves admin, Markdown and intentionally renamed pages', () => {
    expect(isNativePlazaAlias({ ...plaza, visibility: 'admin' }, settings, viewer, site)).toBe(false)
    expect(isNativePlazaAlias({ ...plaza, page_slug: 'guide' }, settings, viewer, site)).toBe(false)
    expect(isNativePlazaAlias({ ...plaza, label: '教程' }, settings, viewer, site)).toBe(false)
  })

  it('does not replace a custom entry until the native entry is visible to the viewer', () => {
    expect(isNativePlazaAlias(plaza, null, viewer, site)).toBe(false)
    expect(isNativePlazaAlias(plaza, {}, viewer, site)).toBe(false)
    const backend = { ...settings, backend_mode_enabled: true }
    expect(isNativePlazaAlias(plaza, backend, viewer, site)).toBe(false)
    expect(isNativePlazaAlias(plaza, backend, { ...viewer, isAdmin: true }, site)).toBe(true)
  })
})
