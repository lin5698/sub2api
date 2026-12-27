export const zh = {
  title: '缓存价覆盖试算 · 非真实命中，不改变账单',
  scope: '本页按账单分组的基准目标试算，排除探针，不含模型单独设置。翻页和筛选只影响本页结果。',
  expand: '查看完整周期试算', collapse: '收起周期试算',
  period: '近 {hours} 小时 · {count} 笔', coverage: '模拟缓存价覆盖率',
  periodScope: '周期汇总包含你在本组的全部密钥，按模型适用的目标合并计算，不受本页筛选影响。用量可能含计费补偿和探针。',
  loading: '正在读取周期用量…', retry: '重试', periodEmpty: '这个周期没有可参与试算的输入。',
  periodIncomplete: '部分时段的用量尚未核验，暂不提供周期结果。', periodError: '暂时无法读取周期用量，本页试算仍可查看。',
  target: '分组基准目标',
  eligible: '参与试算的输入',
  recorded: '记录中的缓存读取',
  additional: '模拟补足的输入',
  writesIncluded: '计入缓存写入',
  writesExcluded: '不计缓存写入',
  sample: '本页 {count} 笔 · 单位为 Token',
  trajectory: '累计模拟 · 按时间从早到晚',
  checkpoint: '前 {count} 笔',
  progress: '记录读取 {read}，假设额外覆盖 {additional}，共 {eligible} 个输入 Token'
}

export const en = {
  title: 'Cache-price simulation · Does not measure cache hits or change your bill',
  scope: 'This page uses the billing group baseline and excludes probes and model overrides. Filters and pagination affect only this page.',
  expand: 'View full-period estimate', collapse: 'Hide full-period estimate',
  period: 'Last {hours}h · {count} request | Last {hours}h · {count} requests', coverage: 'Simulated cache-price coverage',
  periodScope: 'Includes all your keys in this group, grouped by the applicable model target, independent of page filters. May include billing adjustments and probes.',
  loading: 'Loading usage for this period…', retry: 'Retry', periodEmpty: 'No eligible input for this period.',
  periodIncomplete: 'Some usage is still unverified. A full-period estimate is unavailable.', periodError: 'Could not load this period. Your page estimate is still available.',
  target: 'Group target',
  eligible: 'Eligible input',
  recorded: 'Recorded cache reads',
  additional: 'Extra input at cache price',
  writesIncluded: 'Includes cache writes',
  writesExcluded: 'Excludes cache writes',
  sample: '{count} request on this page · Tokens | {count} requests on this page · Tokens',
  trajectory: 'Cumulative simulation · Earliest to latest',
  checkpoint: 'First request | First {count} requests',
  progress: '{read} recorded reads and {additional} extra simulated tokens out of {eligible} input tokens'
} satisfies Record<keyof typeof zh, string>
