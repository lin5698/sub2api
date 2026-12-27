package migrations

import (
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// TS-02 C-4：253 只新增 groups.scheduling_strategy 列（默认 inherit）与 CHECK 约束，
// 不改写任何历史列/数据。
func TestGroupSchedulingStrategyMigration(t *testing.T) {
	content, err := FS.ReadFile("253_group_scheduling_strategy.sql")
	require.NoError(t, err)

	sql := strings.Join(strings.Fields(string(content)), " ")
	require.Contains(t, sql,
		"ALTER TABLE groups ADD COLUMN IF NOT EXISTS scheduling_strategy VARCHAR(20) NOT NULL DEFAULT 'inherit';")
	require.Contains(t, sql,
		"ADD CONSTRAINT groups_scheduling_strategy_check CHECK (scheduling_strategy IN ('inherit', 'stable', 'balanced', 'latency'));")

	// 幂等：先按 pg_constraint 名判定再建，重复执行不报错。
	require.Contains(t, sql, "IF NOT EXISTS ( SELECT 1 FROM pg_constraint")
	require.Contains(t, sql, "COMMENT ON COLUMN groups.scheduling_strategy IS")

	// 不得改写历史：没有 UPDATE/DELETE/DROP COLUMN 之类的破坏性语句。
	comments := regexp.MustCompile("(?ms)/\\*.*?\\*/|--[^\n]*")
	body := strings.ToUpper(string(comments.ReplaceAll(content, nil)))
	require.NotContains(t, body, "DROP COLUMN")
	require.NotContains(t, body, "DROP CONSTRAINT")
	require.NotContains(t, body, "DELETE FROM")
	require.NotRegexp(t, regexp.MustCompile(" UPDATE GROUPS "), body)
}

// 迁移器按完整文件名排序和校验。上游已使用预留的 246–250，且与 fork 在 251、252 同号。
// 保留每个历史文件，防止只检查编号时漏掉同号文件被覆盖、改名或删除。
func TestSchedulingStrategyMigrationNumbering(t *testing.T) {
	content, err := FS.ReadFile("253_group_scheduling_strategy.sql")
	require.NoError(t, err)
	require.NotEmpty(t, content)
	// 253 的语义不得被后续迁移改写：仍只新增该列并保留原 CHECK 约束。
	require.Contains(t, string(content), "scheduling_strategy VARCHAR(20) NOT NULL DEFAULT 'inherit'")

	entries, err := FS.ReadDir(".")
	require.NoError(t, err)

	var names []string
	for _, entry := range entries {
		name := entry.Name()
		if !entry.IsDir() && strings.HasSuffix(name, ".sql") && name >= "246" {
			names = append(names, name)
		}
	}
	require.Equal(t, []string{
		"246_enable_gemini_image_generation_groups.sql",
		"247_scoped_admin_api_keys.sql",
		"248_group_image_count_billing.sql",
		"249_add_usage_logs_api_key_cost_index_notx.sql",
		"249_mcp_oauth.sql",
		"250_openai_cache_write_ttl.sql",
		"251_group_force_openai_ultrafast.sql",
		"251_group_usage_rollup_nonblocking_build.sql",
		"251_native_currency_pricing.sql",
		"252_api_key_group_links.sql",
		"252_channel_pricing_ultrafast_multiplier.sql",
		"253_group_scheduling_strategy.sql",
		"254_group_high_availability.sql",
		"255_group_video_price_plans.sql",
		"256_yunmao_orders.sql",
		"257_video_tasks.sql",
		"258_relax_group_link_authorization_check.sql",
		"259_live_settlements.sql",
		"260_usage_stats_repair.sql",
		"261_merge_group_usage_rollup_invalidation.sql",
		"262_usage_probes.sql",
		"263_fresh_usage_stats_boundary.sql",
		"264_cyber_security_events.sql",
		"265_widen_usage_log_identifiers.sql",
		"266_add_group_probe_policy.sql",
		"267_ops_probe_events.sql",
		"268_usage_stats_repair_audit.sql",
		"269_usage_dashboard_retained_days.sql",
		"270_device_guard.sql",
		"271_affiliate_guard.sql",
		"272_affiliate_event_queue_notx.sql",
		"273_affiliate_payout.sql",
		"274_affiliate_source_terms.sql",
		"275_affiliate_review_evidence.sql",
		"276_affiliate_source_setting_changes.sql",
		"277_account_upstream_balances.sql",
	}, names)
}
