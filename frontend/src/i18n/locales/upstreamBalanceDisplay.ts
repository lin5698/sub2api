export const upstreamBalanceDisplayZh = {
  column: '上游余额',
  state: { all: '全部', ok: '正常', low: '余额偏低', empty: '已耗尽', failed: '查询失败', off: '未配置', pending: '待查询', unsupported: '暂不支持' },
  kind: { wallet: '钱包余额', key: '密钥剩余额度', subscription: '套餐剩余', credits: '剩余积分' },
  errors: {
    unsupported: '暂不支持此账号', invalid_source: '上游地址不可用', proxy_unavailable: '代理不可用',
    unauthorized: '上游认证失败', rate_limited: '上游限制查询频率', timeout: '上游查询超时',
    unavailable: '上游暂不可用', invalid_response: '上游返回的数据无效', missing_credentials: '缺少查询凭据',
    source_changed: '账号来源已变更，请重新配置'
  },
  setup: '配置余额查询', details: '查看余额与设置', refresh: '刷新余额', retry: '重试',
  retryAt: '{time} 后可重试',
  querying: '查询中…', loading: '正在加载余额…', loadError: '无法加载上游余额',
  previous: '上次', shared: '{count} 个账号共用', resetAt: '{time} 重置',
  filter: '按余额状态筛选账号', clearFilter: '清除筛选', wallets: '钱包汇总', accounts: '账号列表',
  selected: '查询已选（{count}）', batch: '查询筛选结果（{count}）',
  selectedHint: '查询跨页勾选的已配置账号，共享来源只查一次',
  batchHint: '查询当前筛选范围内所有已配置账号，包含其他页，共享来源只查一次',
  total: '可用总额度', counted: '已计入 {count} 个钱包', dedup: '共享钱包只计一次',
  totalScope: '总额度不随余额状态筛选变化', excluded: '{count} 个钱包的余额待确认，历史值未计入合计',
  other: '账号额度与其他账号', outsideTotal: '未计入合计', empty: '没有符合条件的账号',
  noWallet: '当前筛选下没有钱包余额'
}

export const upstreamBalanceDisplayEn = {
  column: 'Upstream balance',
  state: { all: 'All', ok: 'Normal', low: 'Low balance', empty: 'Exhausted', failed: 'Query failed', off: 'Not configured', pending: 'Not checked', unsupported: 'Unsupported' },
  kind: { wallet: 'Wallet balance', key: 'Key quota left', subscription: 'Plan remaining', credits: 'Credits left' },
  errors: {
    unsupported: 'Unsupported account', invalid_source: 'Invalid upstream address', proxy_unavailable: 'Proxy unavailable',
    unauthorized: 'Upstream authentication failed', rate_limited: 'Upstream rate limit reached', timeout: 'Upstream request timed out',
    unavailable: 'Upstream unavailable', invalid_response: 'Invalid upstream response', missing_credentials: 'Missing credentials',
    source_changed: 'The account source changed. Set up the balance check again.'
  },
  setup: 'Set up balance checks', details: 'View balance and settings', refresh: 'Refresh balance', retry: 'Retry',
  retryAt: 'Retry after {time}',
  querying: 'Checking…', loading: 'Loading balances…', loadError: 'Could not load upstream balances',
  previous: 'Last known', shared: 'Shared by {count} accounts', resetAt: 'Resets {time}',
  filter: 'Filter accounts by balance status', clearFilter: 'Clear filter', wallets: 'Wallet summary', accounts: 'Account list',
  selected: 'Check selected ({count})', batch: 'Check matching ({count})',
  selectedHint: 'Check configured accounts selected across pages. Shared sources are queried once.',
  batchHint: 'Check all configured accounts matching the current filters across pages. Shared sources are queried once.',
  total: 'Total available', counted: '{count} wallets included', dedup: 'Shared wallets are counted once',
  totalScope: 'The balance status filter does not affect the total', excluded: '{count} wallets pending confirmation. Historical values are excluded.',
  other: 'Quotas and other accounts', outsideTotal: 'Excluded from total', empty: 'No matching accounts',
  noWallet: 'No wallets match the current filters'
}
