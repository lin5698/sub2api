export const upstreamBalancePageZh = {
  refreshed: '余额查询完成，已更新 {updated} 个来源，跳过 {skipped} 个。',
  partial: '已更新 {updated} 个来源，{failed} 个失败，跳过 {skipped} 个。',
  failed: '余额查询中断，请查看最新结果后重试。',
  empty: '所选账号没有可查询的余额来源，请先配置余额查询。',
  busy: '正在查询余额，请稍后再试。',
  pending: '已保存设置。点击“刷新余额”可查询当前额度。',
  skipped: '本次跳过 {skipped} 个来源，余额未更新。请稍后再试。',
  unavailable: '当前余额筛选结果为空或尚未就绪，请刷新后重试。'
}

export const upstreamBalancePageEn = {
  refreshed: 'Balance check complete. Updated {updated} sources, skipped {skipped}.',
  partial: 'Updated {updated} sources, failed {failed}, skipped {skipped}.',
  failed: 'The balance check was interrupted. Review the latest results and retry.',
  empty: 'No selected account has a balance source ready to check. Configure one first.',
  busy: 'A balance check is already running. Please try again shortly.',
  pending: 'Settings saved. Select Refresh balance to check the current amount.',
  skipped: 'Skipped {skipped} sources. No balances changed. Please try again later.',
  unavailable: 'The current balance filter is empty or still loading. Refresh and try again.'
}
