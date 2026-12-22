//go:build unit

package repository

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/pkg/usagestats"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestUserAPIKeyUsageIndependentWindows(t *testing.T) {
	setGroupUsageRollupTestTimezone(t)
	db := review29DB(t)
	review29Exec(t, db, `
		CREATE TABLE api_keys(id bigint PRIMARY KEY, user_id bigint, created_at timestamptz, deleted_at timestamptz);
		INSERT INTO api_keys VALUES
			(11,1,now()-interval '60 days',NULL),
			(12,1,now()-interval '2 days',NULL),
			(13,1,now()-interval '2 days',NULL),
			(14,2,now()-interval '2 days',NULL),
			(15,1,now()-interval '2 days',now());
		ALTER TABLE usage_logs ADD COLUMN api_key_id bigint;
		UPDATE usage_stats_repair_control SET raw_safe_from=now()-interval '45 days';
		INSERT INTO usage_logs(user_id,api_key_id,created_at,actual_cost) VALUES
			(1,11,now()-interval '31 days',100),
			(1,11,now()-interval '4 days',7),
			(1,11,now(),2),
			(1,12,now()-interval '1 day',3),
			(1,12,now(),1),
			(1,12,now()+interval '1 day',100),
			(2,14,now(),20);
		UPDATE usage_stats_repair_days SET state='quarantine'
			WHERE day_start <= now()-interval '4 days' AND day_end > now()-interval '4 days'`)
	svc := service.NewUsageService(newUsageLogRepositoryWithSQL(nil, db), nil, nil, nil)
	ctx := context.Background()
	read := func(ctx context.Context) string {
		t.Helper()
		stats, err := svc.GetUserAPIKeyUsageStats(ctx, 1, []int64{11, 12, 13, 14, 15})
		require.NoError(t, err)
		data, err := json.Marshal(stats)
		require.NoError(t, err)
		return string(data)
	}
	const partial = `{
		"11":{"api_key_id":11,"today_actual_cost":2,"total_actual_cost":null},
		"12":{"api_key_id":12,"today_actual_cost":1,"total_actual_cost":4},
		"13":{"api_key_id":13,"today_actual_cost":0,"total_actual_cost":0}}`
	require.JSONEq(t, partial, read(ctx), "a quarantined day only affects older keys and overlapping windows")
	review29Exec(t, db, `UPDATE usage_stats_repair_days SET state='dirty';
		UPDATE usage_stats_repair_control SET raw_safe_from=now()-interval '3 days'`)
	require.JSONEq(t, partial, read(ctx), "retention must be checked even without quarantined days")
	review29Exec(t, db, `UPDATE usage_stats_repair_control SET raw_safe_from=now()-interval '45 days'`)
	const complete = `{
		"11":{"api_key_id":11,"today_actual_cost":2,"total_actual_cost":9},
		"12":{"api_key_id":12,"today_actual_cost":1,"total_actual_cost":4},
		"13":{"api_key_id":13,"today_actual_cost":0,"total_actual_cost":0}}`
	require.JSONEq(t, complete, read(ctx))
	review29Exec(t, db, `UPDATE usage_stats_repair_days SET state='quarantine' WHERE day_start <= now() AND day_end > now()`)
	require.JSONEq(t, `{
		"11":{"api_key_id":11,"today_actual_cost":null,"total_actual_cost":null},
		"12":{"api_key_id":12,"today_actual_cost":null,"total_actual_cost":null},
		"13":{"api_key_id":13,"today_actual_cost":null,"total_actual_cost":null}}`, read(ctx))
	local := usagestats.WithLocalUsage(ctx)
	require.JSONEq(t, complete, read(local))
	review29Exec(t, db, "DELETE FROM usage_stats_repair_control")
	require.JSONEq(t, complete, read(local))
}
