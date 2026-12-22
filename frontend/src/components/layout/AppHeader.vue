<template>
  <header class="sticky top-0 z-30" :class="isClassic ? 'classic-header glass border-b border-gray-200/50 dark:border-dark-700/50' : 'portal-header'">
    <div class="flex items-center justify-between px-2" :class="isClassic ? 'h-16 gap-2 sm:px-4 md:px-6' : 'h-full gap-1 sm:gap-2 sm:px-5 lg:gap-3 lg:px-[25px]'">
      <div class="flex min-w-0 items-center" :class="isClassic ? 'gap-2 text-ink sm:gap-4' : 'gap-1 text-ink lg:hidden'">
        <button
          type="button"
          aria-controls="portal-sidebar"
          :aria-expanded="appStore.mobileOpen"
          @click="toggleMobileSidebar"
          class="btn btn-icon shrink-0 hover:bg-black/10 lg:hidden"
          :aria-label="t('common.toggleMenu')"
        >
          <Icon name="menu" size="md" />
        </button>
        <div v-if="isClassic" class="min-w-0">
          <div class="sm:flex sm:items-center sm:gap-3">
            <h1 class="truncate text-lg font-semibold text-ink">{{ pageTitle }}</h1>
            <span v-if="$slots.pageMeta" class="title-block-meta shrink-0"><slot name="pageMeta" /></span>
          </div>
          <p v-if="pageDescription" class="hidden truncate text-xs text-gray-500 dark:text-dark-400 lg:block" :title="pageDescription">{{ pageDescription }}</p>
        </div>
        <div v-else class="truncate text-sm font-semibold" :title="siteName">{{ siteName }}</div>
      </div>

      <button
        v-if="!isClassic && hasServices"
        type="button"
        aria-haspopup="dialog"
        :aria-label="t('nav.searchServices')"
        class="topbar-search flex h-11 w-11 shrink-0 items-center justify-center gap-2 text-sm text-ink-soft hover:bg-black/10 sm:h-8 sm:w-auto sm:min-w-32 sm:max-w-md sm:flex-1 sm:justify-start sm:rounded-sm sm:border sm:border-rule sm:bg-surface sm:px-3 sm:text-ink-faint sm:hover:bg-surface sm:hover:text-ink"
        @click="emit('search')"
      >
        <Icon name="search" size="md" />
        <span class="hidden truncate sm:block">{{ t('nav.searchServices') }}</span>
      </button>

      <div class="flex items-center" :class="isClassic ? 'min-w-0 gap-1 sm:gap-3' : 'portal-tools shrink-0 sm:gap-0.5'">
        <AnnouncementBell v-if="user" />

        <a
          v-if="docUrl"
          :href="docUrl"
          target="_blank"
          rel="noopener noreferrer"
          :class="isClassic
            ? 'hidden sm:flex items-center gap-1.5 rounded-lg px-2.5 py-1.5 text-sm font-medium text-ink-soft hover:bg-paper-inset hover:text-ink'
            : 'btn hidden px-2 text-[0.8125rem] text-ink-soft hover:bg-black/10 hover:text-ink sm:inline-flex'"
          :aria-label="t('nav.docs')"
          :title="t('nav.docs')"
        >
          <Icon name="book" size="sm" />
          <span :class="isClassic ? 'hidden sm:inline' : 'hidden xl:inline'">{{ t('nav.docs') }}</span>
        </a>

        <router-link
          v-if="user && hasServices && modelPlazaEnabled"
          :to="{ path: '/model-plaza', query: { embedded: '1' } }"
          :title="t('nav.modelPlaza')"
          :aria-label="t('nav.modelPlaza')"
          :class="isClassic
            ? 'flex items-center gap-1.5 rounded-lg px-2.5 py-1.5 text-sm font-medium text-ink-soft hover:bg-paper-inset hover:text-ink'
            : 'btn hidden px-2 text-[0.8125rem] text-ink-soft hover:bg-black/10 hover:text-ink sm:inline-flex'"
        >
          <Icon name="grid" size="sm" />
          <span :class="isClassic ? 'hidden sm:inline' : 'hidden xl:inline'">{{ t('nav.modelPlaza') }}</span>
        </router-link>

        <LocaleSwitcher />

        <SubscriptionProgressMini v-if="user && hasServices && !authStore.isSimpleMode && subscriptionFeatureEnabled" />

        <!-- 余额：读数，不是装饰。等宽数字 + 痕量线框 -->
        <div
          v-if="user"
          tabindex="0"
          class="topbar-balance group relative hidden items-center whitespace-nowrap"
          :class="isClassic
            ? 'gap-2 rounded-xl bg-primary-50 px-3 py-1.5 dark:bg-primary-900/20 sm:flex'
            : 'gap-1.5 rounded-sm border border-rule bg-surface px-2.5 py-1 md:flex'"
        >
          <Icon v-if="isClassic" name="creditCard" size="sm" class="text-primary-600 dark:text-primary-400" />
          <span v-else class="hidden font-read text-[0.6875rem] text-ink-faint lg:block">{{ balanceAvailableText }}</span>
          <span class="max-w-32 truncate font-semibold" :class="isClassic ? 'text-sm text-primary-700 dark:text-primary-300' : 'font-read text-xs text-ink'">
            {{ formatHeaderMoney(availableBalance) }}
          </span>
          <span
            v-if="frozenBalance && frozenBalance > 0"
            class="badge badge-warning hidden 2xl:inline-flex"
          >
            {{ balanceFrozenLabel }}
          </span>
          <div
            class="pointer-events-none absolute right-0 top-full z-50 mt-1.5 hidden w-56 border border-rule-strong bg-surface p-3 text-xs group-hover:block group-focus:block"
            style="border-radius: var(--radius-cut); box-shadow: 0 18px 40px -24px rgb(58 53 48 / 0.42)"
          >
            <div class="flex items-center justify-between gap-3">
              <span class="text-ink-soft">{{ balanceAvailableText }}</span>
              <span class="font-read font-medium text-ink">{{ formatHeaderMoney(availableBalance) }}</span>
            </div>
            <div class="mt-2 flex items-center justify-between gap-3">
              <span class="text-ink-soft">{{ balanceFrozenText }}</span>
              <span class="font-read font-medium text-warning-600">{{ formatHeaderMoney(frozenBalance) }}</span>
            </div>
            <div class="mt-2 flex items-center justify-between gap-3 border-t border-rule pt-2">
              <span class="text-ink-soft">{{ balanceTotalText }}</span>
              <span class="font-read font-semibold text-ink">{{ formatHeaderMoney(totalBalance) }}</span>
            </div>
          </div>
        </div>

        <!-- 用户菜单 -->
        <div v-if="user" class="relative" ref="dropdownRef" @keydown.esc="dismissDropdown">
          <button
            ref="userButtonRef"
            type="button"
            @click="toggleDropdown"
            class="flex min-h-11 min-w-11 items-center justify-center gap-2 p-1 transition-colors hover:bg-black/10 xl:min-w-0"
            style="border-radius: var(--radius-cut)"
            :aria-label="t('common.userMenu')"
            :aria-expanded="dropdownOpen"
          >
            <span
              class="topbar-avatar flex items-center justify-center overflow-hidden"
              :class="isClassic
                ? 'h-8 w-8 rounded-xl bg-gradient-to-br from-primary-500 to-primary-600 text-on-signal text-sm font-medium shadow-sm'
                : 'h-7 w-7 rounded-sm border border-rule bg-paper-inset text-ink-soft font-read text-[0.6875rem] font-semibold'"
            >
              <img
                v-if="avatarUrl"
                :src="avatarUrl"
                :alt="displayName"
                class="h-full w-full object-cover"
              >
              <span v-else>{{ userInitials }}</span>
            </span>
            <span class="hidden text-left" :class="isClassic ? 'md:block' : 'xl:block'">
              <span class="block max-w-[6rem] truncate font-medium" :class="isClassic ? 'text-sm text-ink' : 'text-[0.8125rem] text-ink'">
                {{ displayName }}
              </span>
              <span v-if="isClassic" class="block text-xs text-gray-500 dark:text-dark-400">{{ t('admin.users.roles.' + user.role) }}</span>
            </span>
            <Icon name="chevronDown" size="sm" :class="isClassic ? 'hidden text-gray-400 md:block' : 'hidden text-ink-faint xl:block'" />
          </button>

          <transition name="dropdown">
            <div v-if="dropdownOpen" class="dropdown right-0 mt-1.5 max-h-[calc(100dvh-4rem)] w-60 overflow-y-auto overscroll-contain">
              <div class="border-b border-rule px-3 py-2.5">
                <div class="truncate text-[0.8125rem] font-medium text-ink">{{ displayName }}</div>
                <div class="truncate font-read text-[0.6875rem] text-ink-faint">{{ user.email }}</div>
                <div class="mt-1 font-read text-[0.6875rem] text-ink-soft">
                  {{ t('admin.users.roles.' + user.role) }}
                </div>
              </div>

              <!-- 移动端：余额在这里也可见 -->
              <div class="border-b border-rule px-3 py-2" :class="isClassic ? 'sm:hidden' : 'md:hidden'">
                <div class="font-read text-[0.6875rem] text-ink-faint">{{ balanceAvailableText }}</div>
                <div class="font-read text-[0.9375rem] font-semibold text-ink">
                  {{ formatHeaderMoney(availableBalance) }}
                </div>
                <div v-if="frozenBalance && frozenBalance > 0" class="mt-0.5 font-read text-[0.6875rem] text-warning-600">
                  {{ balanceFrozenText }} {{ formatHeaderMoney(frozenBalance) }}
                </div>
              </div>

              <div class="py-1">
                <a v-if="docUrl" :href="docUrl" target="_blank" rel="noopener noreferrer" class="dropdown-item sm:hidden" @click="closeDropdown">
                  <Icon name="book" size="sm" />
                  {{ t('nav.docs') }}
                </a>
                <router-link v-if="hasServices" to="/profile" @click="closeDropdown" class="dropdown-item">
                  <Icon name="user" size="sm" />
                  {{ t('nav.profile') }}
                </router-link>

                <router-link v-if="hasServices" to="/keys" @click="closeDropdown" class="dropdown-item">
                  <Icon name="key" size="sm" />
                  {{ t('nav.apiKeys') }}
                </router-link>

                <a
                  v-if="authStore.isAdmin"
                  href="https://github.com/Wei-Shaw/sub2api"
                  target="_blank"
                  rel="noopener noreferrer"
                  @click="closeDropdown"
                  class="dropdown-item"
                >
                  <svg class="h-4 w-4" fill="currentColor" viewBox="0 0 24 24">
                    <path
                      fill-rule="evenodd"
                      clip-rule="evenodd"
                      d="M12 2C6.477 2 2 6.477 2 12c0 4.42 2.865 8.17 6.839 9.49.5.092.682-.217.682-.482 0-.237-.008-.866-.013-1.7-2.782.604-3.369-1.34-3.369-1.34-.454-1.156-1.11-1.464-1.11-1.464-.908-.62.069-.608.069-.608 1.003.07 1.531 1.03 1.531 1.03.892 1.529 2.341 1.087 2.91.831.092-.646.35-1.086.636-1.336-2.22-.253-4.555-1.11-4.555-4.943 0-1.091.39-1.984 1.029-2.683-.103-.253-.446-1.27.098-2.647 0 0 .84-.269 2.75 1.025A9.578 9.578 0 0112 6.836c.85.004 1.705.114 2.504.336 1.909-1.294 2.747-1.025 2.747-1.025.546 1.377.203 2.394.1 2.647.64.699 1.028 1.592 1.028 2.683 0 3.842-2.339 4.687-4.566 4.935.359.309.678.919.678 1.852 0 1.336-.012 2.415-.012 2.743 0 .267.18.578.688.48C19.138 20.167 22 16.418 22 12c0-5.523-4.477-10-10-10z"
                    />
                  </svg>
                  {{ t('nav.github') }}
                </a>
              </div>

              <div
                v-if="contactInfo"
                class="border-t border-rule px-3 py-2"
              >
                <div class="flex items-start gap-2 text-[0.6875rem] text-ink-soft">
                  <span class="shrink-0">{{ t('common.contactSupport') }}</span>
                  <span class="min-w-0 break-all font-medium text-ink">{{ contactInfo }}</span>
                </div>
              </div>

              <div v-if="showOnboardingButton" class="border-t border-rule py-1">
                <button @click="handleReplayGuide" class="dropdown-item w-full">
                  <Icon name="questionCircle" size="sm" />
                  {{ $t('onboarding.restartTour') }}
                </button>
              </div>

              <div class="border-t border-rule py-1">
                <button
                  @click="handleLogout"
                  class="dropdown-item w-full text-danger-600 hover:bg-danger-50 dark:hover:bg-danger-950/40"
                >
                  <Icon name="login" size="sm" />
                  {{ t('nav.logout') }}
                </button>
              </div>
            </div>
          </transition>
        </div>
      </div>
    </div>
  </header>
</template>
<script setup lang="ts">
import { isClassic } from '@/composables/useInterface'
import { formatCustomerCredit } from '@/utils/billingCredits'
import { ref, computed, onMounted, onBeforeUnmount } from 'vue'
import { useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { useAppStore, useAuthStore, useOnboardingStore } from '@/stores'
import { usePageTitle } from '@/composables/usePageTitle'
import LocaleSwitcher from '@/components/common/LocaleSwitcher.vue'
import SubscriptionProgressMini from '@/components/common/SubscriptionProgressMini.vue'
import AnnouncementBell from '@/components/common/AnnouncementBell.vue'
import Icon from '@/components/icons/Icon.vue'
import { sanitizeUrl } from '@/utils/url'
import { FeatureFlags, isFeatureFlagEnabled } from '@/utils/featureFlags'

defineProps<{ hasServices: boolean }>()
const emit = defineEmits<{ search: [] }>()

const router = useRouter()
const { pageTitle, pageDescription } = usePageTitle()
const { t } = useI18n()
const appStore = useAppStore()
const authStore = useAuthStore()
const onboardingStore = useOnboardingStore()

const user = computed(() => authStore.user)
const dropdownOpen = ref(false)
const dropdownRef = ref<HTMLElement | null>(null)
const userButtonRef = ref<HTMLButtonElement | null>(null)
const contactInfo = computed(() => appStore.contactInfo)
/** 窄屏顶栏显示站名，门户页面标题由横幅展示。 */
const siteName = computed(() => appStore.siteName)
const docUrl = computed(() => sanitizeUrl(appStore.docUrl))
const modelPlazaEnabled = computed(() => isFeatureFlagEnabled(FeatureFlags.modelPlaza))
const avatarUrl = computed(() => user.value?.avatar_url?.trim() || '')
const availableBalance = computed(() => user.value?.balance)
const frozenBalance = computed(() => user.value?.frozen_balance)
const totalBalance = computed(() => availableBalance.value == null || frozenBalance.value == null
  ? null
  : Number(availableBalance.value) + Number(frozenBalance.value))
const balanceAvailableText = computed(() => t('common.availableBalance') === 'common.availableBalance' ? '可用余额' : t('common.availableBalance'))
const balanceFrozenText = computed(() => t('common.frozenBalance') === 'common.frozenBalance' ? '冻结金额' : t('common.frozenBalance'))
const balanceTotalText = computed(() => t('common.totalBalance') === 'common.totalBalance' ? '总余额' : t('common.totalBalance'))
const balanceFrozenLabel = computed(() => `${balanceFrozenText.value} ${formatHeaderMoney(frozenBalance.value)}`)

// 只在标准模式的管理员下显示新手引导按钮
const showOnboardingButton = computed(() => {
  return !authStore.isSimpleMode && user.value?.role === 'admin'
})

const userInitials = computed(() => {
  if (!user.value) return ''
  // Prefer username, fallback to email
  if (user.value.username) {
    return user.value.username.substring(0, 2).toUpperCase()
  }
  if (user.value.email) {
    // Get the part before @ and take first 2 chars
    const localPart = user.value.email.split('@')[0]
    return localPart.substring(0, 2).toUpperCase()
  }
  return ''
})

const displayName = computed(() => {
  if (!user.value) return ''
  return user.value.username || user.value.email?.split('@')[0] || ''
})

// 订阅功能关闭时不挂载顶栏订阅徽章（组件 onMounted 会拉取订阅接口）。
const subscriptionFeatureEnabled = computed(() => isFeatureFlagEnabled(FeatureFlags.subscription))

function toggleMobileSidebar() {
  appStore.toggleMobileSidebar()
}

function toggleDropdown() {
  dropdownOpen.value = !dropdownOpen.value
}

function closeDropdown() {
  dropdownOpen.value = false
}

function dismissDropdown() {
  closeDropdown()
  userButtonRef.value?.focus()
}

async function handleLogout() {
  closeDropdown()
  try {
    await authStore.logout()
  } catch (error) {
    // Ignore logout errors - still redirect to login
    console.error('Logout error:', error)
  }
  await router.push('/login')
}

function handleReplayGuide() {
  closeDropdown()
  onboardingStore.replay()
}

function formatHeaderMoney(value: number | null | undefined) {
  return formatCustomerCredit(value)
}

function handleClickOutside(event: MouseEvent) {
  if (dropdownRef.value && !dropdownRef.value.contains(event.target as Node)) {
    closeDropdown()
  }
}

onMounted(() => {
  document.addEventListener('click', handleClickOutside)
})

onBeforeUnmount(() => {
  document.removeEventListener('click', handleClickOutside)
})
</script>

<style scoped>
/* Only recolor the bell and language triggers, not their dropdown contents. */
.portal-tools :deep(> div > button.h-11),
.portal-tools :deep(> div > button.h-11 svg),
.portal-tools :deep(> div > button.h-11:hover) {
  color: rgb(var(--tool-ink, var(--on-signal)));
}
.portal-tools :deep(> div > button.h-11:hover) { background: rgb(0 0 0 / .1); }
.portal-tools :deep(> div > button.h-11 .bg-signal) { background: rgb(var(--unread-dot, var(--on-signal))); }

.dropdown-enter-active,
.dropdown-leave-active {
  transition: all 0.2s ease;
}

.dropdown-enter-from,
.dropdown-leave-to {
  opacity: 0;
  transform: scale(0.95) translateY(-4px);
}
</style>
