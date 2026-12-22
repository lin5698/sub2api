<template>
  <section v-if="models.length || failed" id="pricing" class="gateway-width py-12">
    <div class="mb-6 flex flex-wrap items-center justify-between gap-4">
      <h2 class="text-3xl font-semibold">{{ t('portal.price') }}</h2>
      <RouterLink class="text-signal" to="/model-plaza">{{ t('nav.modelPlaza') }} →</RouterLink>
    </div>
    <p v-if="failed" role="alert">{{ t('portal.failed') }}</p>
    <div v-else-if="selected" class="space-y-4">
      <label class="block text-sm"
        >{{ t('portal.model') }} · {{ t('portal.group') }}
        <select v-model="index" class="input mt-2 max-w-full">
          <option v-for="({ model, group }, i) in models" :key="i" :value="i">
            {{ model.name }} · {{ group.name }}
          </option>
        </select>
      </label>
      <PlazaGroupSection :group="{ ...selected.group, models: [selected.model] }" />
      <div :key="index" class="flow rounded-xl bg-[#022340] p-5 text-on-signal">
        <p class="mb-3 text-sm text-[#b9e2fa]">{{ t('portal.demo') }}</p>
        <div class="flex flex-wrap items-center gap-3 break-all font-mono text-sm">
          <span>POST {{ endpoint }}</span> → <span>{{ selected.group.name }}</span> →
          <span>{{ selected.model.name }}</span> → <span>Credit</span>
        </div>
      </div>
    </div>
  </section>
  <section id="resources" class="gateway-width py-12">
    <h2 class="mb-6 text-3xl font-semibold">{{ t('portal.resources') }}</h2>
    <div class="grid gap-4 sm:grid-cols-2 lg:grid-cols-[1.3fr_1fr_1fr]" :class="{ paused }">
      <RouterLink
        to="/canvas"
        class="studio relative isolate flex min-h-72 flex-col overflow-hidden rounded-2xl p-6 text-on-signal sm:col-span-2 lg:col-span-1 lg:row-span-2"
      >
        <strong class="text-2xl">{{ t('portal.canvas') }}</strong>
        <p class="mt-2 text-sm leading-6 text-blue-100">{{ t('portal.art') }}</p>
        <div class="frames" aria-hidden="true">
          <img v-for="n in [1, 2, 3]" :key="n" :src="'/gateway/lake' + n + '.webp'" loading="lazy" alt="" />
        </div>
        <span class="mt-auto font-semibold">{{ t('portal.open') }} ↗</span>
      </RouterLink>
      <RouterLink
        v-for="card in cards"
        :key="card.path"
        :to="card.path"
        class="rounded-2xl border border-rule bg-surface p-6 hover:border-signal"
      >
        <span class="float-right text-signal">↗</span><strong class="text-lg">{{ t(card.title) }}</strong>
        <p class="mt-3 text-sm leading-6 text-ink-soft">{{ t('portal.' + card.sub) }}</p>
      </RouterLink>
    </div>
    <div class="mt-6 flex flex-wrap gap-3">
      <RouterLink to="/keys" class="btn btn-primary">{{ t('portal.keys') }}</RouterLink>
      <RouterLink to="/docs" class="btn btn-secondary">{{ t('portal.guide') }}</RouterLink>
    </div>
  </section>
</template>
<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useAppStore } from '@/stores'
import { FeatureFlags, isFeatureFlagEnabled } from '@/utils/featureFlags'
import PlazaGroupSection from '@/components/modelPlaza/PlazaGroupSection.vue'
import { usePortalModels } from './usePortalModels'
import { gatewayRoot, protocolFor, requestFor } from './examples'
defineProps<{ paused: boolean }>()
const app = useAppStore()
const { t } = useI18n()
const { models, failed, enabled } = usePortalModels()
const index = ref(0)
const selected = computed(() => models.value[index.value])
const endpoint = computed(() => {
  const m = selected.value.model
  return (
    gatewayRoot(app.apiBaseUrl) + requestFor(protocolFor(m), m.name, m.pricing?.billing_mode === 'image').path
  )
})
const cards = computed(() => [
  { path: '/docs', title: 'portal.guide', sub: 'docsText' },
  ...(enabled.value ? [{ path: '/model-plaza', title: 'nav.modelPlaza', sub: 'priceText' }] : []),
  { path: '/dashboard', title: 'home.dashboard', sub: 'dashText' },
  ...(isFeatureFlagEnabled(FeatureFlags.channelMonitor)
    ? [{ path: '/monitor', title: 'nav.channelStatus', sub: 'monitorText' }]
    : [])
])
</script>
<style scoped>
.gateway-width {
  width: min(90%, 84rem);
  margin-inline: auto;
  scroll-margin-top: 4rem;
}
.studio {
  background: linear-gradient(125deg, #022340, #075998);
}
.frames {
  display: flex;
  align-items: center;
  justify-content: center;
  min-height: 8rem;
  margin: 1rem 0;
  background: linear-gradient(#badfff, #badfff) center/80% 1px no-repeat;
}
.frames img {
  width: 31%;
  aspect-ratio: 1.3;
  object-fit: cover;
  border: 3px solid #fff9;
  border-radius: 0.7rem;
  box-shadow: 0 8px 25px #03173666;
}
.frames img:nth-child(2) {
  transform: translateY(-10%);
  z-index: 1;
  width: 38%;
}
.flow span {
  padding: 0.5rem 0.8rem;
  background: #ffffff14;
  border-radius: 0.5rem;
}
@media (prefers-reduced-motion: no-preference) {
  .frames img {
    animation: float 4s ease-in-out infinite alternate;
  }
  .frames img:nth-child(2) {
    animation-delay: -2s;
  }
  .paused img {
    animation-play-state: paused;
  }
  .flow span {
    animation: reveal 0.5s both;
  }
  .flow span:nth-child(2) {
    animation-delay: 0.2s;
  }
  .flow span:nth-child(3) {
    animation-delay: 0.4s;
  }
  .flow span:nth-child(4) {
    animation-delay: 0.6s;
  }
}
@keyframes reveal {
  from {
    opacity: 0;
    transform: translateY(6px);
  }
}
@keyframes float {
  to {
    translate: 0 10px;
  }
}
</style>
