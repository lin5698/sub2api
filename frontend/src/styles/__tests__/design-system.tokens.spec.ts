/**
 * 主题令牌契约（project-docs/design/06-theme-redesign.md 与 05-lake-tahoe-liquid-glass.md）：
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

const SCENES = ['blue', 'lake', 'sunset', 'tide', 'horizon'] as const
type Scene = (typeof SCENES)[number]
type Mode = 'light' | 'dark'

function sceneBlock(scene: Scene, mode: Mode): Record<string, string> {
  return declarations(mode === 'light' ? `:root[data-scene='${scene}']` : `:root.dark[data-scene='${scene}']`)
}

function tokens(scene: Scene, mode: Mode): Record<string, string> {
  const sceneTokens = sceneBlock(scene, mode)
  if (mode === 'light') return { ...BASE, ...sceneTokens }
  return { ...BASE, ...DARK, ...sceneBlock(scene, 'light'), ...sceneTokens }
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
    // 变体 A · Azure 门户（Fluent 2）
    light: {
      paper: [245, 246, 248],
      'paper-inset': [239, 240, 242],
      chrome: [255, 255, 255],
      surface: [255, 255, 255],
      ink: [36, 36, 36],
      'ink-soft': [66, 66, 66],
      'ink-faint': [97, 97, 97],
      rule: [224, 224, 224],
      'rule-strong': [110, 110, 110],
      signal: [15, 106, 189],
      'signal-ink': [255, 255, 255]
    },
    dark: {
      paper: [31, 31, 31],
      'paper-inset': [41, 41, 41],
      chrome: [41, 41, 41],
      surface: [41, 41, 41],
      ink: [255, 255, 255],
      'ink-soft': [214, 214, 214],
      'ink-faint': [173, 173, 173],
      rule: [61, 61, 61],
      'rule-strong': [138, 138, 138],
      signal: [71, 158, 245],
      'signal-ink': [10, 10, 10]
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
      paper: [255, 250, 244],
      'paper-inset': [252, 238, 226],
      chrome: [253, 236, 224],
      surface: [255, 255, 255],
      ink: [46, 26, 14],
      'ink-soft': [104, 72, 52],
      'ink-faint': [132, 100, 80],
      rule: [242, 222, 206],
      'rule-strong': [162, 124, 98],
      signal: [172, 66, 18],
      'signal-ink': [255, 255, 255]
    },
    dark: {
      paper: [24, 15, 13],
      'paper-inset': [36, 24, 20],
      chrome: [30, 19, 16],
      surface: [42, 29, 24],
      ink: [248, 238, 230],
      'ink-soft': [204, 182, 168],
      'ink-faint': [164, 140, 126],
      rule: [68, 50, 44],
      'rule-strong': [132, 106, 94],
      signal: [255, 172, 116],
      'signal-ink': [24, 15, 13]
    }
  },
  tide: {
    // 基准帧（data-frame=0，夜间）；1–4 帧见下方 tide frame 用例
    light: {
      paper: [244, 246, 255],
      'paper-inset': [230, 234, 252],
      chrome: [230, 234, 254],
      surface: [255, 255, 255],
      ink: [22, 24, 66],
      'ink-soft': [66, 70, 122],
      'ink-faint': [94, 98, 148],
      rule: [214, 218, 244],
      'rule-strong': [118, 124, 174],
      signal: [66, 70, 196],
      'signal-ink': [255, 255, 255]
    },
    dark: {
      paper: [10, 12, 34],
      'paper-inset': [18, 20, 52],
      chrome: [14, 16, 44],
      surface: [24, 26, 64],
      ink: [234, 236, 255],
      'ink-soft': [178, 182, 224],
      'ink-faint': [142, 146, 192],
      rule: [52, 56, 100],
      'rule-strong': [112, 118, 170],
      signal: [150, 160, 255],
      'signal-ink': [10, 12, 34]
    }
  },
  horizon: {
    light: {
      paper: [248, 246, 240],
      'paper-inset': [238, 235, 227],
      chrome: [243, 241, 235],
      surface: [255, 254, 250],
      ink: [18, 16, 14],
      'ink-soft': [66, 62, 56],
      'ink-faint': [104, 100, 92],
      rule: [224, 220, 212],
      'rule-strong': [122, 116, 106],
      signal: [122, 84, 20],
      'signal-ink': [255, 255, 255]
    },
    dark: {
      paper: [5, 5, 9],
      'paper-inset': [11, 11, 16],
      chrome: [8, 8, 12],
      surface: [15, 15, 22],
      ink: [240, 236, 226],
      'ink-soft': [184, 180, 170],
      'ink-faint': [136, 132, 124],
      rule: [38, 38, 48],
      'rule-strong': [108, 104, 96],
      signal: [232, 196, 128],
      'signal-ink': [14, 12, 8]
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
      it(`${scene} / ${mode} matches the scene palette`, () => {
        for (const name of CORE) {
          expect(rgb(scene, mode, name), `${scene}/${mode} --${name}`).toEqual(EXPECTED[scene][mode][name])
        }
      })
    }
    it(`${scene} scene blocks declare the full token set in both modes`, () => {
      for (const mode of ['light', 'dark'] as const) {
        const block = sceneBlock(scene, mode)
        for (const name of CORE) expect(block, `${scene}/${mode} 缺少 --${name}`).toHaveProperty(name)
      }
    })
  }

  it('light paper stays near-white (min channel >= 240)', () => {
    for (const scene of SCENES) {
      const paper = rgb(scene, 'light', 'paper')
      expect(Math.min(...paper), `${scene} light paper`).toBeGreaterThanOrEqual(240)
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

const HORIZON_ART: Record<Mode, Record<string, Rgb>> = {
  light: {
    'flow-1': [22, 20, 16],
    'flow-2': [84, 80, 72],
    'flow-3': [150, 144, 132],
    dust: [168, 116, 30],
    'halo-1': [150, 136, 110],
    'halo-2': [200, 190, 170],
    ring: [18, 16, 12],
    hole: [30, 27, 22],
    glint: [255, 244, 214]
  },
  dark: {
    'flow-1': [255, 250, 240],
    'flow-2': [184, 186, 194],
    'flow-3': [104, 108, 122],
    dust: [246, 208, 138],
    'halo-1': [232, 222, 200],
    'halo-2': [160, 150, 130],
    ring: [255, 252, 246],
    hole: [2, 2, 4],
    glint: [255, 248, 226]
  }
}

describe('design-system tokens: horizon art (event horizon)', () => {
  for (const mode of ['light', 'dark'] as const) {
    it(`horizon / ${mode} declares the vortex and dust tokens`, () => {
      for (const [name, value] of Object.entries(HORIZON_ART[mode])) {
        expect(rgb('horizon', mode, name), `horizon/${mode} --${name}`).toEqual(value)
      }
    })
  }
})

const TIDE_FRAME_SIGNAL: Record<Mode, Rgb>[] = [
  { light: [66, 70, 196], dark: [150, 160, 255] },
  { light: [168, 52, 108], dark: [255, 150, 190] },
  { light: [8, 100, 182], dark: [118, 200, 255] },
  { light: [146, 44, 166], dark: [226, 150, 255] },
  { light: [0, 112, 90], dark: [110, 240, 200] }
]

function tideFrame(n: number, mode: Mode): Record<string, string> {
  const base = n === 0 ? sceneBlock('tide', mode) : declarations(mode === 'light' ? `:root[data-scene='tide'][data-frame='${n}']` : `:root.dark[data-scene='tide'][data-frame='${n}']`)
  return { ...tokens('tide', mode), ...base }
}

describe('design-system tokens: tide frames (data-frame 0–4)', () => {
  for (const mode of ['light', 'dark'] as const) {
    it(`tide / ${mode} switches --signal and --paper across the five frames`, () => {
      const papers = new Set<string>()
      for (let n = 0; n < 5; n++) {
        const map = tideFrame(n, mode)
        expect(toRgb(map['signal'], map), `tide/${mode} frame ${n} --signal`).toEqual(TIDE_FRAME_SIGNAL[n][mode])
        papers.add(map.paper)
      }
      expect(papers.size).toBe(5)
    })
  }

  for (const mode of ['light', 'dark'] as const) {
    it(`tide / ${mode} keeps every frame and gradient label readable`, () => {
      for (let n = 0; n < 5; n++) {
        const map = tideFrame(n, mode)
        const color = (name: string) => toRgb(map[name], map)
        for (const [fg, bg, min] of CONTRAST_CHECKS) {
          expect(contrast(color(fg), color(bg)), `frame ${n} ${fg}/${bg}`).toBeGreaterThanOrEqual(min)
        }
        const label = toRgb(map['btn-primary-ink'].slice(4, -1), map)
        for (const stop of ['wave-1', 'wave-2']) {
          expect(contrast(label, color(stop)), `frame ${n} ${stop}`).toBeGreaterThanOrEqual(4.5)
        }
        if (mode === 'light') expect(map['nav-active-color']).toBe(map['btn-primary-ink'])
      }
    })
  }

  it('tide dark frames override the light frames instead of inheriting them', () => {
    for (let n = 0; n < 5; n++) {
      expect(tideFrame(n, 'dark').paper, `frame ${n}`).not.toBe(tideFrame(n, 'light').paper)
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
