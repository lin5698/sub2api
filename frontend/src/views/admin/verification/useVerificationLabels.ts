import { useI18n } from 'vue-i18n'
import type { VerificationRecord, VerificationStatus } from '@/api/admin/localCaptcha'
import { formatDateTime } from '@/utils/format'

export const statusBadge: Record<VerificationStatus, string> = {
  passed: 'badge-success', approved: 'badge-success', failed: 'badge-danger', rejected: 'badge-danger',
  limited: 'badge-warning', pending: 'badge-warning', expired: 'badge-gray', error: 'badge-danger',
}

export function needsReview(record: VerificationRecord) {
  return record.kind === 'assist' && record.status === 'pending'
}

export function useVerificationLabels() {
  const { t, te, locale } = useI18n()
  function label(group: string, value?: string) {
    const key = 'verificationRecords.' + group + '.' + value
    return value && te(key) ? t(key) : t('common.unknown')
  }
  function timestamp(value?: string) {
    return formatDateTime(value, undefined, locale.value) || t('common.unknown')
  }
  return { t, label, timestamp }
}
