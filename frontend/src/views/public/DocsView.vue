<template>
  <div class="min-h-screen bg-surface text-ink">
    <header class="sticky top-0 z-20 border-b border-rule bg-surface/95 backdrop-blur">
      <div class="mx-auto flex max-w-[1440px] flex-wrap items-center gap-4 px-5 py-3">
        <RouterLink to="/home" class="flex items-center gap-2 font-semibold"
          ><img class="h-8" src="/logo.svg" alt="" />{{ app.siteName }}</RouterLink
        >
        <div class="relative order-last w-full md:order-none md:mx-auto md:w-96">
          <input
            ref="search"
            v-model="query"
            type="search"
            class="input pr-14"
            :placeholder="t('portal.search')"
            :aria-label="t('portal.search')"
            @keydown.esc="query = ''"
            @keydown.enter.prevent="openFirst"
          />
          <kbd class="pointer-events-none absolute right-3 top-2 text-sm text-ink-soft">⌘ K</kbd>
          <div
            v-if="term"
            class="absolute top-full mt-1 max-h-[55vh] w-full overflow-auto rounded-xl border border-rule bg-surface p-2 shadow-xl"
          >
            <RouterLink
              v-for="hit in results"
              :key="hit.label"
              :to="hit.to"
              class="block break-words rounded-lg p-3 text-sm hover:bg-paper-inset"
              @click="query = ''"
              >{{ hit.label }}</RouterLink
            >
            <p v-if="!results.length" class="p-3">{{ t('portal.empty') }}</p>
          </div>
        </div>
        <RouterLink v-if="enabled" class="ml-auto hidden text-sm md:inline" to="/model-plaza">{{
          t('nav.modelPlaza')
        }}</RouterLink>
        <ScenePicker />
        <LocaleSwitcher />
        <RouterLink class="btn btn-primary ml-auto md:ml-0" to="/dashboard">{{
          t('home.dashboard')
        }}</RouterLink>
      </div>
    </header>
    <main
      class="mx-auto grid max-w-[1440px] items-start gap-6 px-5 py-7 md:grid-cols-[190px_minmax(0,1fr)] md:gap-10 lg:py-12 xl:grid-cols-[220px_minmax(0,1fr)_220px]"
    >
      <nav class="sticky top-24 hidden space-y-1 md:block">
        <div class="mb-4 text-sm font-semibold text-ink-soft">{{ t('portal.guide') }}</div>
        <RouterLink
          v-for="key in chapters"
          :key="key"
          :to="link(key)"
          :class="{ active: chapter === key }"
          class="block rounded-lg px-3 py-2.5"
          >{{ t('portal.' + key) }}</RouterLink
        >
        <RouterLink to="/help" class="block border-t border-rule px-3 py-3 text-sm"
          >{{ t('nav.help') }} ↗</RouterLink
        >
      </nav>
      <article class="min-w-0">
        <div v-if="!isClassic" class="relative mb-5 overflow-hidden rounded-xl px-5 py-8">
          <HomeScene class="compact" />
          <strong class="relative text-on-signal">{{ t('portal.guide') }}</strong>
        </div>
        <details class="mb-5 rounded-lg border border-rule p-3 md:hidden">
          <summary>{{ t('portal.guide') }} / {{ t('portal.toc') }}</summary>
          <RouterLink v-for="key in chapters" :key="key" :to="link(key)" class="block py-2">{{
            t('portal.' + key)
          }}</RouterLink>
          <a
            v-for="row in rows"
            :key="row.id"
            :href="'#doc-' + row.id"
            class="block py-1 text-sm text-signal"
            >{{ row.title }}</a
          >
        </details>
        <p class="text-sm font-medium tracking-widest text-signal">
          {{ t('portal.guide') }} / 0{{ index + 1 }}
        </p>
        <h1 class="mt-2 text-3xl font-semibold md:text-4xl">{{ t('portal.' + chapter) }}</h1>
        <section v-for="(row, i) in rows" :id="'doc-' + row.id" :key="row.id" class="mt-8 scroll-mt-40">
          <h2 class="mb-2 flex items-center gap-3 text-xl font-semibold">
            <span
              class="inline-grid h-7 w-7 shrink-0 place-items-center rounded-full bg-signal/10 text-sm text-signal"
              >{{ i + 1 }}</span
            >{{ row.title }}
          </h2>
          <p class="leading-7 text-ink-soft">{{ row.body }}</p>
          <MediaUnderstanding v-if="row.id === 'mediaTry'" :key="auth.user?.id" :model="mediaModel" :models="models"
            :enabled="enabled" :loading="loading" :failed="failed" @update:model="model = $event" />
          <a v-if="mediaCommands[row.id]" href="/examples/local_video.py" download class="mt-2 inline-block text-sm font-medium text-signal">
            {{ t('portal.localDownload') }} ↓
          </a>
          <div v-if="mediaCommands[row.id] || row.id === 'listen' || row.id === 'hosted'" class="mt-4 overflow-hidden rounded-xl border border-rule bg-paper-inset">
            <div class="flex flex-wrap items-center justify-between gap-2 border-b border-rule px-4 py-2 text-sm">
              <span class="min-w-0 break-all">{{ mediaCommands[row.id] ? 'Shell' : 'Python' }} · {{ mediaModel }}</span>
              <button type="button" class="shrink-0 text-signal" :aria-label="t('portal.copy') + ' · ' + row.title" @click="copyMedia(row.id)">{{ t(copied && copiedMedia === row.id ? 'portal.copied' : 'portal.copy') }}</button>
            </div>
            <pre class="overflow-x-auto p-4 text-sm leading-6"><code>{{ mediaSnippet(row.id) }}</code></pre>
          </div>
          <RouterLink v-if="row.path" :to="row.path" class="mt-2 inline-block text-sm font-medium text-signal"
            >{{ row.action }} →</RouterLink
          >
          <div v-if="row.id === 'first' || row.id === 'config'" class="mt-5 space-y-3">
            <div class="grid gap-3 sm:grid-cols-2">
              <label v-if="chapter === 'clients'"
                >{{ t('portal.config')
                }}<select v-model="client" class="input mt-1">
                  <option v-for="c in clients" :key="c">{{ c }}</option>
                </select></label
              >
              <label v-else
                >{{ t('portal.protocol')
                }}<select v-model="protocol" class="input mt-1">
                  <option v-for="p in protocols" :key="p">{{ p }}</option>
                </select></label
              >
              <label
                >{{ t('portal.model')
                }}<input v-model="model" class="input mt-1" list="models" placeholder="YOUR_MODEL" /><datalist
                  id="models"
                >
                  <option v-for="name in names" :key="name">{{ name }}</option>
                </datalist></label
              >
            </div>
            <p v-if="failed" role="alert">{{ t('portal.failed') }}</p>
            <div class="overflow-hidden rounded-xl bg-[#052441] text-[#e3f5ff]">
              <div class="flex flex-wrap items-center gap-3 border-b border-white/15 px-4 py-2 text-sm">
                <template v-if="chapter !== 'clients'"
                  ><button
                    v-for="l in ['curl', 'Python', 'Node.js']"
                    :key="l"
                    :class="language === l ? 'font-bold underline underline-offset-4' : 'opacity-75'"
                    @click="language = l"
                  >
                    {{ l }}
                  </button></template
                >
                <span v-else>{{ client }}</span>
                <button class="ml-auto rounded-md bg-white/10 px-3 py-1.5" @click="copyToClipboard(code)">
                  {{ t(copied ? 'portal.copied' : 'portal.copy') }}
                </button>
              </div>
              <pre class="overflow-x-auto p-5 text-sm leading-6"><code>{{ code }}</code></pre>
            </div>
          </div>
        </section>
        <footer class="mt-10 flex justify-between border-t border-rule py-6 text-signal">
          <RouterLink v-if="index" :to="link(chapters[index - 1])">← {{ t('portal.prev') }}</RouterLink>
          <RouterLink v-if="index + 1 < chapters.length" class="ml-auto" :to="link(chapters[index + 1])"
            >{{ t('portal.next') }} →</RouterLink
          >
        </footer>
      </article>
      <aside class="sticky top-24 hidden border-l border-rule pl-5 text-sm xl:block">
        <b>{{ t('portal.toc') }}</b>
        <a
          v-for="row in rows"
          :key="row.id"
          :href="'#doc-' + row.id"
          class="mt-4 block text-ink-soft hover:text-signal"
          >{{ row.title }}</a
        >
      </aside>
    </main>
  </div>
</template>
<script setup lang="ts">
import HomeScene from '@/components/portal/HomeScene.vue'
import { isClassic } from '@/composables/useInterface'
import ScenePicker from '@/components/portal/ScenePicker.vue'
import MediaUnderstanding from '@/components/portal/MediaUnderstanding.vue'
import { computed, ref, watch, onMounted, onUnmounted } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { useAppStore, useAuthStore } from '@/stores'
import LocaleSwitcher from '@/components/common/LocaleSwitcher.vue'
import { useClipboard } from '@/composables/useClipboard'
import {
  clients,
  protocols,
  config,
  example,
  gatewayRoot,
  localMediaExample,
  mediaExample,
  protocolFor,
  type MediaExampleMode,
  type Protocol
} from '@/components/portal/examples'
import { usePortalModels } from '@/components/portal/usePortalModels'

const { t } = useI18n()
const route = useRoute(),
  router = useRouter(),
  app = useAppStore(),
  auth = useAuthStore()
const { copied, copyToClipboard } = useClipboard()
const { enabled, models, failed, loading } = usePortalModels()
const chapters = ['start', 'api', 'clients', 'understand', 'create', 'billing', 'errors'] as const
const index = computed(() =>
  Math.max(
    0,
    chapters.findIndex((key) => key === route.query.chapter)
  )
)
const chapter = computed(() => chapters[index.value])
const model = ref(''),
  language = ref('curl'),
  protocol = ref<Protocol>('Responses')
const client = ref<(typeof clients)[number]>('Codex')
const names = computed(() => [...new Set(models.value.map((m) => m.model.name))])
const current = computed(() => models.value.find((m) => m.model.name === model.value)?.model)
const mediaModel = computed(() => model.value.trim() || 'gpt-6.3-astra')
const mediaCommands: Partial<Record<string, MediaExampleMode>> = {
  mp4Audio: 'mp4_audio', localAnalysis: 'local_av', localSeek: 'local_seek'
}
function mediaSnippet(id: string) {
  const root = gatewayRoot(app.apiBaseUrl)
  const mode = mediaCommands[id]
  if (!mode) return mediaExample(root, mediaModel.value, id === 'hosted')
  const question = mode === 'mp4_audio' ? t('portal.mp4AudioQuestion') : t('portal.localExampleQuestion')
  return localMediaExample(root, mediaModel.value, question, mode)
}
const copiedMedia = ref('')
async function copyMedia(id: string) {
  if (await copyToClipboard(mediaSnippet(id))) copiedMedia.value = id
}
const code = computed(() => {
  const root = gatewayRoot(app.apiBaseUrl)
  const id = model.value.trim() || 'YOUR_MODEL'
  return chapter.value === 'clients'
    ? config(root, client.value, id)
    : example(root, protocol.value, id, current.value?.pricing?.billing_mode === 'image', language.value)
})
const link = (key: string) => ({
  path: '/docs',
  query: { chapter: key, model: model.value || undefined, protocol: protocol.value }
})
const articles = computed(() => {
  const item = (id: string, path = '', label = 'portal.' + id) => ({
    id,
    title: t('portal.' + id),
    body: t('portal.' + id + 'Text'),
    path,
    action: t(label)
  })
  const first = item('first')
  return {
    start: [
      item('account', '/dashboard', 'home.dashboard'),
      item('keys', '/keys'),
      item('choose', enabled.value ? '/model-plaza' : '', 'nav.modelPlaza'),
      first,
      item('check', '/usage')
    ],
    api: [{ ...first, title: t('portal.example'), body: protocols.join(' · ') + ' — ' + first.body }],
    clients: [
      {
        ...item('config', '/keys', 'nav.apiKeys'),
        body: clients.join(' · ') + ' — ' + t('portal.configText')
      }
    ],
    understand: [
      item('mediaTry'), item('mp4Audio'), item('localAnalysis'), item('localSeek'),
      item('listen'), item('hosted'), item('localVideo')
    ],
    create: [
      item('direct', '/canvas', 'portal.open'),
      item('reference', '/canvas', 'portal.open'),
      item('story', '/video-tasks', 'portal.video')
    ],
    billing: ['credit', 'groups', 'peak', 'media', 'usage', 'recharge'].map((id) => ({
      id,
      title: t('help.user.' + id + '.title'),
      body: t('help.user.' + id + '.intro'),
      path: '/help',
      action: t('nav.help')
    })),
    errors: [
      ...Object.entries({
        '401': 'unauth',
        '403': 'denied',
        '429': 'limit',
        '502': 'gateway',
        '503': 'busy'
      }).map(([id, key]) => ({
        id,
        title: 'HTTP ' + id,
        body: t('portal.' + key),
        path: '/usage',
        action: t('portal.usage')
      })),
      item('missing', '/keys', 'nav.apiKeys')
    ]
  }
})
const rows = computed(() => articles.value[chapter.value])
const query = ref(''),
  search = ref<HTMLInputElement>()
const term = computed(() => query.value.trim().toLowerCase())
const results = computed(() =>
  [
    ...chapters.flatMap((key) =>
      articles.value[key].map((row) => ({
        label: t('portal.' + key) + ' / ' + row.title,
        body: row.body,
        to: { path: '/docs', query: { chapter: key, section: row.id } }
      }))
    ),
    ...models.value.map(({ group, model: m }) => ({
      label: m.name + ' · ' + group.name,
      body: '',
      to: { path: '/docs', query: { chapter: 'api', model: m.name, protocol: protocolFor(m) } }
    }))
  ]
    .filter((hit) => (hit.label + ' ' + hit.body).toLowerCase().includes(term.value))
    .slice(0, 30)
)
function openFirst() {
  if (results.value.length) {
    void router.push(results.value[0].to)
    query.value = ''
  }
}
function shortcut(e: KeyboardEvent) {
  if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'k') {
    e.preventDefault()
    search.value?.focus()
  }
}
watch(
  () => route.query,
  (q) => {
    model.value = typeof q.model === 'string' ? q.model : ''
    protocol.value = protocols.find((p) => p === q.protocol) ?? 'Responses'
  },
  { immediate: true }
)
watch(current, (m) => {
  if (m && !route.query.protocol) protocol.value = protocolFor(m)
})
onMounted(() => window.addEventListener('keydown', shortcut))
onUnmounted(() => window.removeEventListener('keydown', shortcut))
</script>
<style scoped>
.active,
nav a:hover {
  color: rgb(var(--signal));
  background: rgb(var(--signal) / 0.08);
}
section:target h2 {
  color: rgb(var(--signal));
}
</style>
