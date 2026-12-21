/**
 * 主题令牌契约（project-docs/design/04-theme-color-review.md §3.2 / §3.3 / §3.4）：
 * 解析 design-system.css 的 :root / .dark / 场景块，校验 5 个场景 × 浅深两套的取值与 WCAG 对比度。
 */
import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { describe, expect, it } from 'vitest'

const cssPath = resolve(__dirname, '../design-system.css')
const css = readFileSync(cssPath, 'utf8').replace(/\/\*[\s\S]*?\*\//g, '')

type Rgb = [number, number, number]

function declarations(selector: string): Record<string, string> {
  const out: Record<string, string> = {}
  const escaped = selector.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')
  const re = new RegExp(`(?:^|[}\\s])${escaped}\\s*\\{([^}]*)\\}`, 'g')
  let found = false
  for (const match of css.matchAll(re)) {
    found = true
    for (const decl of match[1].matchAll(/--([a-z0-9-]+)\s*:\s*([^;]+);/g)) {
      out[decl[1]] = decl[2].trim()
    }
  }
  if (!found) throw new Error(`design-system.css 缺少选择器 ${selector}`)
  return out
}

function toRgb(value: string, map: Record<string, string>, depth = 0): Rgb {
  const ref = value.match(/^var\(--([a-z0-9-]+)\)$/)
  if (ref) {
    if (depth > 8) throw new Error(`var() 循环引用: ${value}`)
    if (!(ref[1] in map)) throw new Error(`未定义的令牌 --${ref[1]}`)
    return toRgb(map[ref[1]], map, depth + 1)
  }
  const m = value.match(/^(\d{1,3})\s+(\d{1,3})\s+(\d{1,3})$/)
  if (!m) throw new Error(`令牌值不是 RGB 三元组: ${value}`)
  return [Number(m[1]), Number(m[2]), Number(m[3])]
}

const BASE = declarations(':root')
const DARK = declarations('.dark')

const SCENES = ['blue', 'lake', 'sunset', 'tide', 'signal'] as const
type Scene = (typeof SCENES)[number]
type Mode = 'light' | 'dark'

function sceneBlock(scene: Scene, mode: Mode): Record<string, string> {
  if (scene === 'blue') return {}
  return declarations(mode === 'light' ? `:root[data-scene='${scene}']` : `:root.dark[data-scene='${scene}']`)
}

function tokens(scene: Scene, mode: Mode): Record<string, string> {
  const sceneTokens = sceneBlock(scene, mode)
  return mode === 'light' ? { ...BASE, ...sceneTokens } : { ...BASE, ...DARK, ...sceneTokens }
}

function rgb(scene: Scene, mode: Mode, name: string): Rgb {
  const map = tokens(scene, mode)
  if (!(name in map)) throw new Error(`缺少令牌 --${name} (${scene}/${mode})`)
  return toRgb(map[name], map)
}

const lin = (c: number) => {
  const v = c / 255
  return v <= 0.03928 ? v / 12.92 : Math.pow((v + 0.055) / 1.055, 2.4)
}
const lum = ([r, g, b]: Rgb) => 0.2126 * lin(r) + 0.7152 * lin(g) + 0.0722 * lin(b)
const contrast = (a: Rgb, b: Rgb) => {
  const x = lum(a)
  const y = lum(b)
  return (Math.max(x, y) + 0.05) / (Math.min(x, y) + 0.05)
}

const CORE = [
  'paper',
  'paper-inset',
  'chrome',
  'surface',
  'ink',
  'ink-soft',
  'ink-faint',
  'rule',
  'rule-strong',
  'signal',
  'signal-ink'
] as const

const EXPECTED: Record<Scene, Record<Mode, Record<(typeof CORE)[number], Rgb>>> = {
  blue: {
    light: {
      paper: [252, 253, 255],
      'paper-inset': [238, 243, 251],
      chrome: [233, 240, 251],
      surface: [255, 255, 255],
      ink: [20, 28, 44],
      'ink-soft': [62, 76, 100],
      'ink-faint': [88, 102, 126],
      rule: [222, 230, 241],
      'rule-strong': [126, 140, 162],
      signal: [0, 92, 176],
      'signal-ink': [255, 255, 255]
    },
    dark: {
      paper: [10, 16, 28],
      'paper-inset': [16, 25, 40],
      chrome: [15, 24, 40],
      surface: [20, 30, 48],
      ink: [236, 241, 249],
      'ink-soft': [176, 190, 208],
      'ink-faint': [136, 152, 174],
      rule: [42, 56, 78],
      'rule-strong': [102, 120, 148],
      signal: [122, 176, 248],
      'signal-ink': [10, 16, 28]
    }
  },
  lake: {
    light: {
      paper: [250, 253, 255],
      'paper-inset': [232, 244, 251],
      chrome: [225, 240, 250],
      surface: [255, 255, 255],
      ink: [12, 38, 54],
      'ink-soft': [44, 80, 100],
      'ink-faint': [72, 106, 124],
      rule: [210, 230, 241],
      'rule-strong': [106, 136, 154],
      signal: [4, 104, 150],
      'signal-ink': [255, 255, 255]
    },
    dark: {
      paper: [10, 19, 27],
      'paper-inset': [16, 29, 39],
      chrome: [14, 26, 37],
      surface: [20, 36, 48],
      ink: [228, 240, 247],
      'ink-soft': [184, 202, 214],
      'ink-faint': [154, 177, 193],
      rule: [44, 64, 80],
      'rule-strong': [98, 124, 144],
      signal: [104, 204, 242],
      'signal-ink': [10, 19, 27]
    }
  },
  sunset: {
    light: {
      paper: [255, 252, 249],
      'paper-inset': [252, 239, 230],
      chrome: [253, 235, 223],
      surface: [255, 255, 255],
      ink: [48, 28, 16],
      'ink-soft': [104, 72, 52],
      'ink-faint': [130, 98, 78],
      rule: [242, 221, 205],
      'rule-strong': [166, 128, 102],
      signal: [174, 72, 22],
      'signal-ink': [255, 255, 255]
    },
    dark: {
      paper: [24, 16, 14],
      'paper-inset': [34, 24, 21],
      chrome: [31, 20, 17],
      surface: [40, 29, 25],
      ink: [248, 238, 230],
      'ink-soft': [204, 182, 168],
      'ink-faint': [164, 140, 126],
      rule: [66, 50, 44],
      'rule-strong': [132, 106, 94],
      signal: [255, 172, 116],
      'signal-ink': [24, 16, 14]
    }
  },
  tide: {
    light: {
      paper: [252, 252, 255],
      'paper-inset': [238, 237, 252],
      chrome: [234, 232, 253],
      surface: [255, 255, 255],
      ink: [30, 26, 72],
      'ink-soft': [72, 64, 118],
      'ink-faint': [100, 92, 142],
      rule: [220, 218, 244],
      'rule-strong': [132, 124, 178],
      signal: [82, 68, 176],
      'signal-ink': [255, 255, 255]
    },
    dark: {
      paper: [14, 14, 34],
      'paper-inset': [22, 22, 50],
      chrome: [20, 20, 46],
      surface: [28, 28, 60],
      ink: [236, 234, 252],
      'ink-soft': [182, 178, 214],
      'ink-faint': [144, 140, 182],
      rule: [54, 54, 94],
      'rule-strong': [114, 110, 162],
      signal: [188, 176, 255],
      'signal-ink': [14, 14, 34]
    }
  },
  signal: {
    light: {
      paper: [250, 255, 254],
      'paper-inset': [228, 247, 243],
      chrome: [222, 246, 240],
      surface: [255, 255, 255],
      ink: [8, 46, 44],
      'ink-soft': [38, 86, 82],
      'ink-faint': [66, 110, 104],
      rule: [204, 234, 229],
      'rule-strong': [104, 142, 136],
      signal: [0, 106, 100],
      'signal-ink': [255, 255, 255]
    },
    dark: {
      paper: [8, 22, 22],
      'paper-inset': [14, 33, 32],
      chrome: [13, 30, 29],
      surface: [18, 40, 38],
      ink: [226, 244, 240],
      'ink-soft': [166, 194, 190],
      'ink-faint': [126, 158, 152],
      rule: [40, 68, 66],
      'rule-strong': [94, 130, 126],
      signal: [92, 230, 214],
      'signal-ink': [8, 22, 22]
    }
  }
}

const CONTRAST_CHECKS: Array<[string, string, number]> = [
  ['ink', 'paper', 12],
  ['ink', 'surface', 12],
  ['ink', 'paper-inset', 12],
  ['ink', 'chrome', 12],
  ['ink-soft', 'paper', 7],
  ['ink-soft', 'surface', 7],
  ['ink-soft', 'paper-inset', 7],
  ['ink-soft', 'chrome', 7],
  ['ink-faint', 'paper', 4.5],
  ['ink-faint', 'surface', 4.5],
  ['ink-faint', 'paper-inset', 4.5],
  ['ink-faint', 'chrome', 4.5],
  ['rule-strong', 'paper', 3],
  ['rule-strong', 'surface', 3],
  ['rule-strong', 'paper-inset', 3],
  ['signal', 'paper', 4.5],
  ['signal', 'surface', 4.5],
  ['signal-ink', 'signal', 5.5],
  ['status-success', 'paper', 4.5],
  ['status-success', 'surface', 4.5],
  ['status-warning', 'paper', 4.5],
  ['status-warning', 'surface', 4.5],
  ['status-danger', 'paper', 4.5],
  ['status-danger', 'surface', 4.5],
  ['status-neutral', 'paper', 4.5],
  ['status-neutral', 'surface', 4.5]
]

describe('design-system tokens: per-scene palettes', () => {
  for (const scene of SCENES) {
    for (const mode of ['light', 'dark'] as const) {
      it(`${scene} / ${mode} matches the §3.2–§3.3 palette`, () => {
        for (const name of CORE) {
          expect(rgb(scene, mode, name), `${scene}/${mode} --${name}`).toEqual(EXPECTED[scene][mode][name])
        }
      })
    }
    it(`${scene} scene blocks declare the full token set in both modes`, () => {
      if (scene === 'blue') return
      for (const mode of ['light', 'dark'] as const) {
        const block = sceneBlock(scene, mode)
        for (const name of CORE) expect(block, `${scene}/${mode} 缺少 --${name}`).toHaveProperty(name)
      }
    })
  }

  it('light paper stays near-white (min channel >= 249)', () => {
    for (const scene of SCENES) {
      const paper = rgb(scene, 'light', 'paper')
      expect(Math.min(...paper), `${scene} light paper`).toBeGreaterThanOrEqual(249)
    }
  })
})

describe('design-system tokens: contrast', () => {
  for (const scene of SCENES) {
    for (const mode of ['light', 'dark'] as const) {
      it(`${scene} / ${mode} passes WCAG thresholds`, () => {
        const failures: string[] = []
        for (const [fg, bg, min] of CONTRAST_CHECKS) {
          const ratio = contrast(rgb(scene, mode, fg), rgb(scene, mode, bg))
          if (ratio < min) failures.push(`${fg}/${bg} ${ratio.toFixed(2)} < ${min}`)
        }
        expect(failures).toEqual([])
      })
    }
  }

  it('solid status controls keep light labels readable in both themes', () => {
    const failures: string[] = []
    for (const mode of ['light', 'dark'] as const) {
      const label = rgb('blue', mode, 'on-signal')
      for (const family of ['oxide', 'moss', 'ochre']) {
        for (const suffix of ['solid', 'solid-hover', 'solid-active']) {
          const bg = rgb('blue', mode, `c-${family}-${suffix}`)
          const ratio = contrast(label, bg)
          if (ratio < 4.5) failures.push(`${mode} ${family}-${suffix} ${ratio.toFixed(2)}`)
        }
      }
    }
    expect(failures).toEqual([])
  })
})

describe('theme-color sync (useTheme.ts / index.html)', () => {
  it('useTheme.ts PAPER matches every scene block --paper', async () => {
    const src = readFileSync(resolve(__dirname, '../../composables/useTheme.ts'), 'utf8')
    for (const scene of SCENES) {
      const m = src.match(new RegExp(`${scene}:\\s*\\{\\s*light:\\s*'(#[0-9a-f]{6})',\\s*dark:\\s*'(#[0-9a-f]{6})'`))
      expect(m, `useTheme.ts PAPER.${scene}`).not.toBeNull()
      for (const [i, mode] of (['light', 'dark'] as const).entries()) {
        const hex = m![i + 1]
        const parsed: Rgb = [1, 3, 5].map((o) => parseInt(hex.slice(o, o + 2), 16)) as Rgb
        expect(parsed, `${scene}/${mode} theme-color`).toEqual(rgb(scene, mode, 'paper'))
      }
    }
  })
})

const LAKE_GLASS_TOKENS = [
  'glass-blur',
  'glass-sat',
  'glass-bright',
  'veil',
  'veil-a',
  'veil-b',
  'glass-soft',
  'glass-soft-a',
  'glass-strong',
  'glass-strong-a',
  'glass-inset',
  'glass-inset-a',
  'glass-head',
  'glass-head-a',
  'rim-hi',
  'rim-hi-a',
  'rim-mid-a',
  'rim-low-a',
  'sheen-a',
  'bounce',
  'bounce-a',
  'glass-hairline',
  'glass-hairline-a',
  'inset-hair-a',
  'glass-shadow',
  'glass-shadow-a',
  'glass-elev',
  'chip-a',
  'scrim',
  'scrim-a'
] as const

function stripComments(src: string): string {
  return src.replace(/\/\*[\s\S]*?\*\//g, '')
}

function cssRules(src: string): Array<{ prelude: string; body: string }> {
  const out: Array<{ prelude: string; body: string }> = []
  let i = 0
  const text = stripComments(src)
  while (i < text.length) {
    const open = text.indexOf('{', i)
    if (open === -1) break
    const prelude = text.slice(i, open).trim()
    let depth = 1
    let j = open + 1
    while (j < text.length && depth > 0) {
      if (text[j] === '{') depth++
      else if (text[j] === '}') depth--
      j++
    }
    out.push({ prelude, body: text.slice(open + 1, j - 1) })
    i = j
  }
  return out
}

describe('lake Liquid Glass tokens (lake-only)', () => {
  for (const mode of ['light', 'dark'] as const) {
    it(`lake / ${mode} declares every glass token`, () => {
      const block = sceneBlock('lake', mode)
      for (const name of LAKE_GLASS_TOKENS) expect(block, `lake/${mode} 缺少 --${name}`).toHaveProperty(name)
    })
  }

  it('non-lake scenes do not declare glass tokens', () => {
    for (const scene of SCENES) {
      if (scene === 'lake') continue
      for (const mode of ['light', 'dark'] as const) {
        const block = sceneBlock(scene, mode)
        for (const name of LAKE_GLASS_TOKENS) expect(block, `${scene}/${mode} 不应声明 --${name}`).not.toHaveProperty(name)
      }
    }
  })

  it('the lake skin section only targets data-scene=lake', () => {
    const marker = css.indexOf(":root[data-scene='lake'] .lake-wall {")
    expect(marker).toBeGreaterThan(-1)
    const skin = css.slice(marker)
    const offenders = cssRules(skin)
      .map((r) => r.prelude)
      .filter((p) => p && !p.startsWith('@media') && !p.startsWith('@supports') && !p.includes("data-scene='lake'"))
    expect(offenders).toEqual([])
  })
})
