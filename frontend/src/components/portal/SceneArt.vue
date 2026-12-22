<template>
  <div class="scene-bg" :class="{ paused }" aria-hidden="true">
    <div v-if="theme === 'blue'" class="bg-blue"></div>
    <div v-else-if="theme === 'sunset'" class="bg-sunset">
      <i class="sun"></i><i class="m m4"></i><i class="m m1"></i><i class="m m2"></i><i class="m m3"></i>
    </div>
    <div
      v-else-if="theme === 'horizon'"
      class="bg-horizon"
      :style="{ '--h-flow': resourceUrl('hFlow'), '--h-glow': resourceUrl('hGlow') }"
    >
      <i class="nebula"></i>
      <i class="stars"></i>
      <svg class="hole" viewBox="0 0 760 760">
        <defs>
          <radialGradient :id="resourceId('hHalo')" cx="50%" cy="50%" r="50%">
            <stop offset="0" style="stop-color: rgb(var(--halo-1))" stop-opacity="0.26" />
            <stop offset="0.45" style="stop-color: rgb(var(--halo-2))" stop-opacity="0.1" />
            <stop offset="1" style="stop-color: rgb(var(--halo-2))" stop-opacity="0" />
          </radialGradient>
          <radialGradient :id="resourceId('hFlow')" gradientUnits="userSpaceOnUse" cx="0" cy="0" r="386">
            <stop offset="0.295" style="stop-color: rgb(var(--flow-1))" stop-opacity="0" />
            <stop offset="0.33" style="stop-color: rgb(var(--flow-1))" stop-opacity="0.95" />
            <stop offset="0.44" style="stop-color: rgb(var(--flow-2))" stop-opacity="0.78" />
            <stop offset="0.66" style="stop-color: rgb(var(--flow-2))" stop-opacity="0.42" />
            <stop offset="0.86" style="stop-color: rgb(var(--flow-3))" stop-opacity="0.18" />
            <stop offset="1" style="stop-color: rgb(var(--flow-3))" stop-opacity="0" />
          </radialGradient>
          <filter :id="resourceId('hGlow')" x="-60%" y="-60%" width="220%" height="220%">
            <feGaussianBlur stdDeviation="4" result="b" />
            <feMerge><feMergeNode in="b" /><feMergeNode in="SourceGraphic" /></feMerge>
          </filter>
          <clipPath :id="resourceId('hBack')"><rect x="-420" y="-420" width="840" height="420" /></clipPath>
          <clipPath :id="resourceId('hFront')"><rect x="-420" y="0" width="840" height="420" /></clipPath>
        </defs>
        <circle class="h-halo" cx="380" cy="380" r="372" :fill="resourceUrl('hHalo')" />

        <!-- 背面流线：被黑洞本体遮住的上半圈漩涡 -->
        <g class="h-plane" transform="translate(380 380) rotate(-24)">
          <g :clip-path="resourceUrl('hBack')">
            <g transform="scale(1 0.42)">
              <g class="h-orbit">
                <circle class="h-bbox" cx="0" cy="0" r="392" />
                <g ref="flowBack" class="h-flow"></g>
              </g>
            </g>
          </g>
        </g>

        <!-- 事件视界本体：纯黑视界 + 白光子环 + 外圈细环 -->
        <circle class="h-core" cx="380" cy="380" r="112" />
        <circle class="h-ring2" cx="380" cy="380" r="128" />
        <circle class="h-photon" cx="380" cy="380" r="112" />

        <!-- 正面流线：挡在视界前的下半圈漩涡 -->
        <g class="h-plane" transform="translate(380 380) rotate(-24)">
          <g :clip-path="resourceUrl('hFront')">
            <g transform="scale(1 0.42)">
              <g class="h-orbit">
                <circle class="h-bbox" cx="0" cy="0" r="392" />
                <g ref="flowFront" class="h-flow"></g>
              </g>
            </g>
          </g>
        </g>

        <!-- 暖金尘埃轨道 -->
        <g ref="dustHost" class="h-dust"></g>
      </svg>
    </div>
    <div v-else-if="theme === 'tide'" class="bg-tide">
      <svg class="tide-svg" fill="none" viewBox="0 0 1440 900" preserveAspectRatio="none">
        <defs>
          <linearGradient :id="resourceId('tw1')" x1="0" y1="0" x2="1" y2="0">
            <stop offset="0" style="stop-color: rgb(var(--wave-1))" stop-opacity="0" />
            <stop offset="0.28" style="stop-color: rgb(var(--wave-1))" stop-opacity="0.9" />
            <stop offset="0.68" style="stop-color: rgb(var(--wave-2))" stop-opacity="0.9" />
            <stop offset="1" style="stop-color: rgb(var(--wave-2))" stop-opacity="0" />
          </linearGradient>
          <linearGradient :id="resourceId('tw2')" x1="0" y1="0" x2="1" y2="0">
            <stop offset="0" style="stop-color: rgb(var(--wave-3))" stop-opacity="0" />
            <stop offset="0.34" style="stop-color: rgb(var(--wave-3))" stop-opacity="0.85" />
            <stop offset="0.74" style="stop-color: rgb(var(--wave-1))" stop-opacity="0.85" />
            <stop offset="1" style="stop-color: rgb(var(--wave-1))" stop-opacity="0" />
          </linearGradient>
          <linearGradient :id="resourceId('tw3')" x1="0" y1="0" x2="1" y2="0">
            <stop offset="0" style="stop-color: rgb(var(--wave-2))" stop-opacity="0" />
            <stop offset="0.4" style="stop-color: rgb(var(--wave-2))" stop-opacity="0.8" />
            <stop offset="0.8" style="stop-color: rgb(var(--wave-3))" stop-opacity="0.8" />
            <stop offset="1" style="stop-color: rgb(var(--wave-3))" stop-opacity="0" />
          </linearGradient>
        </defs>
        <path class="w w1" d="M-120 250 C 220 70, 520 420, 820 250 S 1340 40, 1580 260" :stroke="resourceUrl('tw1')" />
        <path class="w w2" d="M-120 640 C 260 470, 560 800, 900 600 S 1380 430, 1580 620" :stroke="resourceUrl('tw2')" />
        <path class="w w3" d="M-120 460 C 300 330, 560 580, 880 430 S 1340 300, 1580 470" :stroke="resourceUrl('tw3')" />
        <path class="l l1" d="M-120 250 C 220 70, 520 420, 820 250 S 1340 40, 1580 260" :stroke="resourceUrl('tw1')" />
        <path class="l l2" d="M-120 640 C 260 470, 560 800, 900 600 S 1380 430, 1580 620" :stroke="resourceUrl('tw2')" />
      </svg>
      <i class="glow g1"></i><i class="glow g2"></i>
    </div>
  </div>
</template>
<script setup lang="ts">
import { ref, useId, watch } from 'vue'
import { paused, theme } from '@/composables/useScene'

// 页面背景和横幅可以同时存在，SVG 的渐变、滤镜和裁剪引用只指向当前实例。
const instanceId = useId()
const resourceId = (name: string) => instanceId + '-' + name
const resourceUrl = (name: string) => 'url(#' + resourceId(name) + ')'

const flowBack = ref<SVGGElement | null>(null)
const flowFront = ref<SVGGElement | null>(null)
const dustHost = ref<SVGGElement | null>(null)

// v-if 切换场景时会替换 SVG 节点，等三个容器就绪后只生成一次几何图形。
watch([flowBack, flowFront, dustHost], ([back, front, dust], _, onCleanup) => {
  if (back && front && dust) onCleanup(startHorizon(back, front, dust))
}, { flush: 'sync' })

// 事件视界：银白流线绕黑洞旋成的漩涡骨架 + 暖金尘埃轨道（与效果稿 theme-redesign.js 的 buildHorizon 同源）
function startHorizon(back: SVGGElement, front: SVGGElement, dustEl: SVGGElement) {
  const NS = 'http://www.w3.org/2000/svg'
  const make = (tag: string, attrs: Record<string, string | number>) => {
    const el = document.createElementNS(NS, tag)
    for (const k in attrs) el.setAttribute(k, String(attrs[k]))
    return el
  }
  let seed = 20261222
  const rnd = () => {
    seed = (seed * 1664525 + 1013904223) >>> 0
    return seed / 4294967296
  }

  const N = 88
  const lines: { d: string; w: string; bright: boolean; brightW: string }[] = []
  for (let i = 0; i < N; i++) {
    const phase = (i / N) * Math.PI * 2 + (rnd() - 0.5) * 0.08
    const turns = 0.96 + rnd() * 0.36
    const r0 = 113 + rnd() * 5
    const r1 = 290 + rnd() * 96
    const steps = 56
    const pts: string[] = []
    for (let k = 0; k <= steps; k++) {
      const u = k / steps
      const r = r0 + (r1 - r0) * Math.pow(u, 1.12)
      const th = phase + turns * Math.PI * 2 * u
      pts.push((r * Math.cos(th)).toFixed(1) + ' ' + (r * Math.sin(th)).toFixed(1))
    }
    lines.push({
      d: 'M ' + pts.join(' L '),
      w: (0.5 + rnd() * 0.85).toFixed(2),
      bright: rnd() < 0.14,
      brightW: (1.6 + rnd() * 0.6).toFixed(2)
    })
  }
  const fill = (host: SVGGElement) => {
    for (let i = 0; i < lines.length; i++) {
      const ln = lines[i]
      host.appendChild(make('path', { d: ln.d, 'stroke-width': ln.bright ? ln.brightW : ln.w }))
      if (i % 3 === 0) {
        const st = make('path', { d: ln.d, class: 'h-streak', 'stroke-width': (1.1 + rnd() * 0.9).toFixed(2) })
        st.style.setProperty('--dur', (6.5 + rnd() * 5.5).toFixed(2) + 's')
        st.style.setProperty('--delay', (-rnd() * 9).toFixed(2) + 's')
        st.setAttribute('stroke-dasharray', (30 + Math.round(rnd() * 30)).toFixed(0) + ' 480')
        host.appendChild(st)
      }
    }
  }
  fill(back)
  fill(front)

  // 尘埃：在倾斜盘面内公转，内圈快外圈慢
  const dust: { el: SVGCircleElement; r: number; a0: number; w: number }[] = []
  for (let i = 0; i < 130; i++) {
    const r = 118 + Math.pow(rnd(), 1.6) * 110 + (i % 11 === 0 ? rnd() * 110 : 0)
    const c = make('circle', { r: (0.4 + rnd() * 1.0).toFixed(2) }) as SVGCircleElement
    dustEl.appendChild(c)
    dust.push({ el: c, r, a0: rnd() * Math.PI * 2, w: 0.2 * Math.pow(150 / r, 1.5) })
  }
  const tilt = (-24 * Math.PI) / 180
  const sq = 0.42
  const drawDust = (t: number) => {
    for (let i = 0; i < dust.length; i++) {
      const d = dust[i]
      const a = d.a0 + d.w * t
      const x = d.r * Math.cos(a)
      const y = d.r * Math.sin(a) * sq
      d.el.setAttribute('cx', (380 + x * Math.cos(tilt) - y * Math.sin(tilt)).toFixed(1))
      d.el.setAttribute('cy', (380 + x * Math.sin(tilt) + y * Math.cos(tilt)).toFixed(1))
    }
  }
  drawDust(0)

  const reducedMotion = window.matchMedia('(prefers-reduced-motion: reduce)')
  let raf: number | null = null
  let last: number | null = null
  let elapsed = 0
  const tick = (now: number) => {
    // 恢复后的第一帧重新取时，暂停时长不计入轨道运动。
    last ??= now
    if (now - last >= 50) {
      elapsed += now - last
      drawDust(elapsed / 1000)
      last = now
    }
    raf = requestAnimationFrame(tick)
  }
  const stop = () => {
    if (raf !== null) cancelAnimationFrame(raf)
    raf = null
    last = null
  }
  const syncMotion = () => {
    if (paused.value || reducedMotion.matches) stop()
    else if (raf === null) raf = requestAnimationFrame(tick)
  }
  reducedMotion.addEventListener('change', syncMotion)
  const stopWatching = watch(paused, syncMotion, { immediate: true })
  return () => {
    stopWatching()
    reducedMotion.removeEventListener('change', syncMotion)
    stop()
  }
}
</script>
