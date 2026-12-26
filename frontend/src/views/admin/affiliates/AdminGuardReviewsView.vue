<template>
  <AppLayout>
    <div class="space-y-5">
      <nav class="flex flex-wrap gap-2 border-b border-rule pb-3" :aria-label="t('affiliateGuard.title')">
        <RouterLink
          v-for="tab in tabs" :key="tab" :to="{ query: { tab } }"
          :aria-current="active === tab ? 'page' : undefined"
          :class="['btn btn-sm', active === tab ? 'btn-primary' : 'btn-secondary']"
        >
          {{ t('affiliateGuard.tabs.' + tab) }}
        </RouterLink>
      </nav>
      <GuardPolicyForm v-if="active === 'policy'" />
      <AffiliateSourceEvents v-else-if="active === 'sources'" />
      <GuardReviewQueue v-else :key="active" :type="active" />
    </div>
  </AppLayout>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { RouterLink, useRoute } from 'vue-router'
import AppLayout from '@/components/layout/AppLayout.vue'
import AffiliateSourceEvents from './AffiliateSourceEvents.vue'
import GuardPolicyForm from './GuardPolicyForm.vue'
import GuardReviewQueue from './GuardReviewQueue.vue'

const { t } = useI18n()
const route = useRoute()
const tabs = ['affiliate', 'sources', 'device', 'policy'] as const
const active = computed(() => {
  const tab = route.query.tab
  return tab === 'sources' || tab === 'device' || tab === 'policy' ? tab : 'affiliate'
})
</script>
