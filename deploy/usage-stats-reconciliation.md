# 用量自动重算与计费核验

## 系统自动处理

管理端和个人端直接使用服务端统计。`usage_basis=local` 指系统数据库中的 `usage_logs`，无需在用户设备导出、补录或运行脚本。服务端在账号权限内，按所选时区、起止时间和筛选条件汇总所有匹配明细。计费去重键和用量记录未配对，不能据此推断用量丢失。零实扣明细保留原请求数、Token、标准价和实扣。

部署时按正常流程执行迁移 `268_usage_stats_repair_audit.sql`。服务账号需能读写既有修复队列和聚合表，读取控制表与用量明细，查询和追加审计记录并使用其序列。服务中的分钟任务处理到期脏日后，每轮再选取一个已结束的 `quarantine / billing_usage_gap` 自然日，即使没有脏日也会运行。目标日必须符合应用时区、明细和分组保留边界，没有重叠隔离，且分组汇总未在重建。

后台在同一事务内按明细核对小时、日、小时用户、日用户和分组汇总。有差异才重算，复核一致后写入 `operation=rebuild` 审计。失败会回滚并记录错误，后续轮次继续处理。迟到写入会推进日期版本并触发重新核对。同版本已重算或明确回滚的日期不会反复处理。后台不改用量明细、扣费、余额、计费隔离或可信起点。

查询成功后，趋势图按自然小时或日期覆盖整个所选区间，Top 12 按每位入榜用户分别显示。没有匹配记录的时段记为 0，整段没有记录时合计为 0。不会写入虚构的明细、模型、用户或扣款。查询失败仍显示错误。北京时间 2026-12-20 15:05:08.276 至 12-21 15:05:08.276 共跨 25 个自然小时，首尾两小时只计入窗口内记录。

`usage_coverage.excluded` 标明仍待核实的时段，这些时段的真实用量也计入统计。后台重算成功后，下一次查询不再把该日标为用量待核实。计费仍在核验时通过 `billing_review_until` 单独提示导出限制。滚动窗口会在标记时段移出时重新查询，固定范围保持原起止时间。`verified_totals` 只表示连续、已正式核实的完整自然日。

## 正式核验的适用范围

省略 `usage_basis` 的接口和正式导出保留严格核验规则。只有需要正式解除计费隔离时，才由获授权的运维人员执行以下流程。`reconcile-usage-day` 仅处理 `quarantine / billing_usage_gap`。目标自然日必须已结束，起点不早于 `raw_safe_from`，且没有其他重叠隔离。保留边界日按 [现存明细核定流程](accept-dashboard-day.md) 处理。其他原因先查来源，禁止手工改状态、放宽可信起点或批量把差异记为零。

## 准备与只读审计

确认目标环境已通过正常发布流程执行 `268_usage_stats_repair_audit.sql`。CLI 不自动迁移。先在隔离副本演练。在仓库根目录打开 Bash，显式配置 `PGHOST`、`PGPORT`、`PGDATABASE`、`PGUSER`、`PGSSLMODE`，沿用已配置的认证。决议、证据、备份和报告存放在仓库外受限目录，路径不得含密钥。以下每一步都要检查退出码，出错立即停止。

- `audit`、`preview`、`verify` 用只读账号，需读取控制表、修复日、去重热表及归档、用量明细、API 密钥归属、聚合表和审计记录。
- `apply`、`rollback` 用授权维护账号。还需能锁定去重热表和归档、`usage_logs` 及 `billing_usage_entries`，插入或撤销本次恢复的明细，更新控制和修复状态，重建目标日聚合，追加审计并使用相应序列。工具不写余额、结算流水或计费去重记录。安排维护窗口，暂停相关写入和聚合重建，锁持有期间其他请求可能排队。

```bash
cd backend
umask 077
WORK=$(mktemp -d)
printf '%s\n' "$WORK"
go build -o "$WORK/reconcile" ./cmd/reconcile-usage-day
read -r -p '目标日期 YYYY-MM-DD  ' DAY
read -r -p '应用 IANA 时区  ' ZONE
ARGS=(--date "$DAY" --timezone "$ZONE")
psql -X -v ON_ERROR_STOP=1 -v zone="$ZONE" <<'SQL'
SELECT current_database(), current_user, c.timezone_name, c.timezone_name = :'zone' AS matches_app,
       c.raw_safe_from AT TIME ZONE c.timezone_name AS local_safe_from, c.generation,
       g.timezone_name AS group_zone, g.expired_before, g.closed_before, g.building_until
FROM usage_stats_repair_control c JOIN usage_group_rollup_state g USING (id) WHERE c.id=1;
SELECT timezone_name, reason_code, COUNT(*) AS days, MIN(day_start), MAX(day_end)
FROM usage_stats_repair_days WHERE state='quarantine' GROUP BY timezone_name, reason_code;
SQL
```

定期执行上述两条查询。第一条须返回一行，核对库名、账号、时区与可信起点。遇到时区不符、控制行缺失、分组数据过期或正在重建时先停止。第二条用于跟踪隔离数量和新增原因。

```bash
"$WORK/reconcile" audit "${ARGS[@]}" --output "$WORK/template.json" > "$WORK/audit.json"
cat "$WORK/audit.json"
cp "$WORK/template.json" "$WORK/reviewed.json"
```

`audit` 在标准输出报告隔离区间、两类差异数、当日现有合计 `current` 和各层不匹配数 `differences`。含请求标识的模板以权限 `0600` 新建，已有文件不会被覆盖。以 `(request_id, api_key_id)` 逐条核对原始请求、重试、归档、计费与结算流水，检查跨午夜匹配。历史报告中的差异数量不能作为单条记录的处理依据。

## 填写决议与证据

保留模板中的 `date`、`timezone`、`generation` 和 `decisions` 全部原始数据。如果 `audit` 已确认当天没有未配对项，保留空数组 `decisions: []`，仍须复核合计与指纹。后台 `rebuild` 的空数组仅表示它不做计费决议，不能用来证明计费记录已配对。

每条只填写 `resolution`、`evidence_path`、`evidence_sha256`。使用绝对路径，若用相对路径则从命令运行目录解析。每条证据文件是一个独立 JSON 对象，`source_ref` 指向可复查的原始存档或流水。哈希用于检查文件是否改变，原始证据的真实性和业务含义由复核人确认。

| 差异 | 核对结论 | 处理 |
|---|---|---|
| `missing_log` | `restore_log` | 有完整原始用量和实扣证据，恢复原始明细 |
| `missing_log` | `no_usage` | 原始记录证实未产生用量，例如无效重试，保留去重键 |
| `missing_dedup` | `confirm_log` | 证据证实现存明细及实际扣款准确，保留原值。实扣为零且标准价为正时同样需要证据 |
| 任意 | `unresolved` | 原始证据不足、金额冲突或请求无法归属时，记录疑点，整日继续隔离 |

下面是 `confirm_log` 证据的虚构示例。前三个字段必须与决议相符。`no_usage` 使用同样结构并填写对应结论。

```json
{"request_id":"req-example","api_key_id":91,"resolution":"confirm_log","source_ref":"archive/review/receipt-91"}
```

仅 `restore_log` 还须包含 `log` 对象，从可信归档取 `to_jsonb(l) - 'id'` 形式的完整 `usage_logs` 原行。保留匹配的请求和密钥、用户、账号、分组、模型、当日带偏移的原始 `created_at`、全部计数、标志和精确十进制费用，包括有默认值的非空列。禁止套用当下价格、估算缺失字段或用浮点数重写金额。若应扣未扣，单独处理收入差异，禁止在核对中补扣。

```bash
read -r -p '待核对的证据文件绝对路径  ' EVIDENCE
shasum -a 256 "$EVIDENCE"
```

将输出的 64 位小写摘要填到对应条目的 `evidence_sha256`，包括文件末尾换行在内的字节必须保持不变。不得丢弃未解决项或改写模板中的原始金额。

## 预览与受控发布

```bash
"$WORK/reconcile" preview "${ARGS[@]}" --plan "$WORK/reviewed.json" > "$WORK/preview.json"
cat "$WORK/preview.json"
```

复核 `projected` 中的请求、Token、标准价、实扣、账号成本和 `current` 的差额，逐项与独立核对表及上游证据比较。记录核准的 `fingerprint`。如版本、差异、证据或指纹变化，停止并重新审计，禁止自动采纳新指纹重试。

执行前保存可恢复的数据库快照及恢复点，在隔离实例试恢复，确认当天明细、审计和聚合可读。另行保管原始证据及决议。切换到维护账号，再次查验数据库身份，仅在确认备份可用、证据齐全且已获写入授权后执行。

```bash
read -r -p '复核通过的 fingerprint  ' FINGERPRINT
read -r -p '本次操作者  ' OPERATOR
"$WORK/reconcile" apply "${ARGS[@]}" --plan "$WORK/reviewed.json" \
  --expected-fingerprint "$FINGERPRINT" --operator "$OPERATOR" --execute > "$WORK/applied.json"
cat "$WORK/applied.json"
```

记录 `audit_id`。工具在事务中复核、按证据恢复、重算小时和日汇总及其用户集合与分组汇总、核验并发布。`no_usage` 和 `confirm_log` 仍可存在物理未配对记录，其依据保存在审计决议中。核验时检查这些记录有无新增或变更，不能要求物理差异数一律清零。

## 只读核验

切回只读账号。以下为 `Asia/Shanghai` 的 2026-12-20 案例，其他日期按实际故障窗口修改。区间左闭右开，时间戳成对传入、重叠目标日，跨度不超过 168 小时。省略两个时间参数时仅核验当日发布。

```bash
START=2026-12-20T15:05:08.276+08:00
END=2026-12-21T15:05:08.276+08:00
"$WORK/reconcile" verify "${ARGS[@]}" --start-time "$START" --end-time "$END" > "$WORK/verified.json"
cat "$WORK/verified.json"
psql -X -v ON_ERROR_STOP=1 -v day="$DAY" -v zone="$ZONE" -v start="$START" -v finish="$END" <<'SQL'
SELECT d.state, d.reason_code, d.generation, d.applied_generation, c.generation AS control_generation,
       c.raw_safe_from, a.id, a.operation, a.operator_name, a.created_at, a.reverses_id, a.after_totals
FROM usage_stats_repair_control c JOIN usage_stats_repair_days d USING (timezone_name)
JOIN usage_stats_repair_audit a USING (timezone_name, day_start)
WHERE d.timezone_name=:'zone' AND d.day_start=(:'day'::date::timestamp AT TIME ZONE :'zone')
ORDER BY a.id DESC;
SELECT COUNT(*) AS requests,
       SUM(input_tokens::bigint + output_tokens + cache_creation_tokens + cache_read_tokens) AS tokens,
       SUM(total_cost) AS total_cost, SUM(actual_cost) AS actual_cost,
       SUM(COALESCE(account_stats_cost,total_cost) * COALESCE(account_rate_multiplier,1))::numeric(20,10) AS account_cost
FROM usage_logs WHERE created_at >= :'start'::timestamptz AND created_at < :'finish'::timestamptz;
SQL
```

1. 目标日为 `clean / reconciled_billing_usage_gap`，`applied_generation = generation`。五层 `differences` 均为零，`current` 等于预览的 `projected`，`raw_safe_from` 未变，控制代际已递增。再观察修复队列与聚合任务下一轮运行结果。
2. `verify` 在同一快照中检查指定窗口的明细完整性和最近连续的已核实日报 `verified_totals`。第二条 SQL 计算该窗口的独立合计，须与输出的 `window_totals` 和相同时间范围的核对表一致。当天合计和跨日 24 小时合计分开比较。
3. 用已授权管理员会话请求 `GET /api/v1/admin/dashboard/snapshot-v2`，传入相同的 `start_time`、`end_time`、`timezone`、`granularity=hour`、`include_users_trend=true`、`users_trend_limit=12` 和 `include_group_stats=true`。查询参数中的 `+` 编码成 `%2B`。确认 HTTP 200、`data.usage_coverage.excluded` 为空、`unavailable_sections` 为空或省略，检查趋势、模型、分组及 Top 12。核对趋势请求及 Token 总和，Top 12 仅代表入榜用户。分别以 `metric=tokens` 和 `metric=actual_cost` 检查 `/api/v1/admin/dashboard/users-trend`。刷新此前已查看的昨日和近 24 小时，验证未复用旧隔离状态。
4. 全量累计仍受历史缺口影响时，`stats.verified_totals` 只显示最近连续、已发布的完整自然日。若 12 月 15 日起各日报齐全，在 12 月 21 日应覆盖 15 至 20 日。若仍有其他隔离或缺日报，按实际区间核对。

以下时间仅针对严格核验。若 20 日仍隔离且没有新增缺口，21 日可单独核验。滚动 24 小时于北京时间 2026-12-22 00:00 移出该隔离日，固定窗口要等 20 日解除隔离后才能全段核验。若明细可信起点为 12 月 15 日 00:00，解除 20 日隔离后，滚动 168 小时也须到 12 月 22 日 00:00 才到达可信起点。以上窗口均可直接查看系统统计。

## 受控回滚

提交结果不明时先查上面的审计 SQL，避免重复执行。确需撤销时核对目标日最近一次发布的 `audit_id`，保存当前快照，再次进入维护窗口并切换维护账号。只允许撤销仍与发布版本一致的记录。若有后续写入、关联流水或版本冲突，停止操作，在隔离副本中核查备份与后续变更。

```bash
read -r -p '要撤销的 apply audit_id  ' AUDIT_ID
read -r -p '回滚操作者  ' OPERATOR
"$WORK/reconcile" rollback "${ARGS[@]}" --audit-id "$AUDIT_ID" --operator "$OPERATOR" --execute
```

回滚仅撤销该次恢复的明细，恢复原有聚合与隔离状态并追加审计。若分组水位自发布后未变，会同时恢复原保留起点和发布边界。若其他分组任务已更新水位，则保留新起点，发布上界不得越过重新隔离日。重新执行审计查询，验证 `reverses_id`、控制代际、原始可信起点、原有合计和隔离提示。保留原有审计记录，不得手工降低代际。确认后恢复正常写入与聚合任务。
