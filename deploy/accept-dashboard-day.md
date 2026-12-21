# 核定仪表盘累计中的保留边界日

核定仅允许仪表盘的连续已核验累计采用当天尚存的明细。该日仍处于隔离状态，不补齐历史，不改用量明细、账单或余额。当天明细后续发生增删改，核定即失效，需重新预览和审核。

## 只读预览

在仓库根目录打开 Bash，使用现有 PostgreSQL 连接环境（`PGHOST`、`PGPORT`、`PGDATABASE`、`PGUSER`、`PGSSLMODE`），沿用已配置的认证。确认目标库后，输入本地日期和与修复控制表完全一致的 IANA 时区名。

```bash
cd backend
psql -X -v ON_ERROR_STOP=1 -c 'SELECT current_database(), timezone_name, raw_safe_from AT TIME ZONE timezone_name AS local_boundary FROM usage_stats_repair_control WHERE id = 1'
read -r -p '本地日期 YYYY-MM-DD  ' DAY
read -r -p '时区名称  ' ZONE
go run ./cmd/accept-dashboard-day --date "$DAY" --timezone "$ZONE"
```

仅接受已结束且仍有明细的自然日，且 `day_start < raw_safe_from < day_end`。该日须为 `quarantine`，原因为 `raw_history_incomplete` 或 `dashboard_accepted_existing`，且无其他重叠隔离记录。

## 备份并核定

任何步骤报错或核对不符都应停止。先核对 `mode=preview` 的日期、时区、请求数、Token 数和实际费用。确认按现存明细核定，再保存可恢复的数据库快照并记录恢复点。未确认备份可用前不要执行核定。

在同一终端按提示逐项输入预览原值。请求数须为正整数，Token 数须为非负整数，费用保留完整十进制精度。

```bash
read -r -p 'requests  ' REQUESTS
read -r -p 'tokens  ' TOKENS
read -r -p 'actual_cost  ' COST
go run ./cmd/accept-dashboard-day --date "$DAY" --timezone "$ZONE" --execute \
  --expected-requests "$REQUESTS" --expected-tokens "$TOKENS" --expected-actual-cost "$COST"
```

命令在同一事务内复核三项总数，重建当天小时、日汇总及对应用户表，并记录核定版本。同一版本已核定时跳过重建。总数变化时重新预览，禁止直接套用新值重试。

## 核验与回退

确认 `mode=accepted` 与预览一致。以下查询应返回一行，状态为 `quarantine`，原因为 `dashboard_accepted_existing`，两个版本号相同，三项合计与预览一致。

```bash
psql -X -v ON_ERROR_STOP=1 -v day="$DAY" -v zone="$ZONE" <<'SQL'
SELECT r.state, r.reason_code, r.generation, r.applied_generation,
       d.total_requests, d.input_tokens + d.output_tokens +
       d.cache_creation_tokens + d.cache_read_tokens AS tokens, d.actual_cost
FROM usage_stats_repair_days r JOIN usage_dashboard_daily d
  ON r.day_start = (d.bucket_date::timestamp AT TIME ZONE r.timezone_name)
WHERE r.timezone_name = :'zone' AND d.bucket_date = :'day'::date;
SQL
```

该日属于最近一段连续可用日报时，仪表盘 `verified_totals.accepted_date` 应为该日。缺失日报会中断累计。

提交结果不明时先查库。若需撤销，将快照恢复至隔离库，暂停相关写入，确认明细版本和保留边界未变。在一个事务内用快照替换目标日的 `usage_dashboard_hourly`、`usage_dashboard_hourly_users`、`usage_dashboard_daily`、`usage_dashboard_daily_users` 和对应的 `usage_stats_repair_days` 记录。小时范围从本地当天零点起，到次日零点前。逐表与快照比对，确认一致后提交并恢复写入。版本或边界已变时停止回退，避免覆盖后续变更。
