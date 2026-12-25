//go:build unit

package repository

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/stretchr/testify/require"
)

func TestPlazaUsageBatch(t *testing.T) {
	db, mock := newSQLMock(t)
	repo := NewPlazaUsageRepository(db)
	ctx := context.Background()
	now := time.Now().UTC()
	batch, err := repo.ReadPlazaUsage(ctx, "openai", "alias", nil, now)
	require.NoError(t, err)
	require.Empty(t, batch)

	// A failed stream must never publish or cache a partial snapshot.
	cause := errors.New("interrupted read")
	rows := sqlmock.NewRows([]string{"pos", "group", "at", "in", "out", "read", "write", "5m", "1h", "30m", "12h"}).
		AddRow(1, 41, now.Add(-time.Minute), 15, 2, 0, 0, 0, 0, 0, 0).
		AddRow(2, 42, now.Add(-time.Hour), 15, 2, 0, 0, 0, 0, 0, 0).
		RowError(1, cause)
	mock.ExpectQuery("WITH coverage AS").WithArgs(now.Add(-7*24*time.Hour), now, "alias", "{41,42}", "openai", 50001).
		WillReturnRows(rows).RowsWillBeClosed()
	batch, err = repo.ReadPlazaUsage(ctx, "openai", "alias", map[int64]int64{42: 0, 41: 0}, now)
	require.ErrorIs(t, err, cause)
	require.Nil(t, batch)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestPlazaUsagePostgres(t *testing.T) {
	db := review29MigratedDB(t)
	review29Exec(t, db, `UPDATE usage_stats_repair_control SET raw_safe_from='2026-08-01 00:00Z', timezone_name='Asia/Shanghai';
INSERT INTO users(id,email,password_hash) VALUES(42,'plaza@example.invalid','fixture');
INSERT INTO groups(id,name,platform) VALUES (41,'direct','openai'),(42,'multi','composite'),(43,'unlisted','openai');
INSERT INTO accounts(id,name,platform,type) VALUES (42,'primary','openai','apikey'),(43,'other','gemini','apikey');
INSERT INTO api_keys(id,user_id,key,name,group_id) VALUES (42,42,'plaza-fixture','fixture',41);
INSERT INTO usage_logs(user_id,api_key_id,account_id,group_id,served_group_id,requested_model,model,created_at,
   input_tokens,output_tokens,cache_read_tokens,cache_creation_tokens,cache_creation_5m_tokens,cache_creation_1h_tokens,
   cache_creation_30m_tokens,cache_creation_12h_tokens,service_tier) VALUES
 (42,42,42,41,42,' alias ','mapped','2026-08-12 10:05Z',10,3,20,25,0,0,19,6,'default'),
 (42,42,42,42,NULL,'','alias','2026-08-12 10:04Z',17,0,0,20,4,8,0,0,'standard'),
 (42,42,42,42,NULL,NULL,'alias','2026-08-12 10:03Z',5,0,0,0,8,2,0,0,NULL),
 (42,42,42,41,NULL,'alias','alias','2026-08-05 10:30Z',7,0,0,2,0,0,0,0,'scale'),
 (42,42,42,41,NULL,'alias','alias','2026-08-05 10:29Z',777,0,0,0,0,0,0,0,NULL),
 (42,42,42,41,NULL,'alias','alias','2026-08-12 10:30Z',777,0,0,0,0,0,0,0,NULL),
 (42,42,43,42,NULL,'alias','alias','2026-08-12 10:10Z',777,0,0,0,0,0,0,0,NULL),
 (42,42,42,41,43,'alias','alias','2026-08-12 10:11Z',777,0,0,0,0,0,0,0,NULL),
 (42,42,42,41,NULL,'wrong','alias','2026-08-12 10:12Z',777,0,0,0,0,0,0,0,NULL),
 (42,42,42,41,NULL,'alias','alias','2026-08-12 10:13Z',777,0,0,10,0,0,9,8,NULL),
 (42,42,42,41,NULL,'alias','alias','2026-08-12 10:14Z',777,0,0,10,9,8,0,0,NULL);
INSERT INTO usage_logs(user_id,api_key_id,account_id,group_id,model,created_at,input_tokens,billing_mode,request_type,
   service_tier,is_probe,long_context_billing_applied,image_count,video_count,image_input_tokens,image_output_tokens,image_size)
SELECT 42,42,42,41,'alias','2026-08-12 10:00Z',CASE WHEN n=1 THEN 0 ELSE 777 END,
       CASE WHEN n=2 THEN 'per_request' ELSE 'token' END,
       CASE n WHEN 3 THEN 4 WHEN 4 THEN 5 ELSE 1 END,
       CASE n WHEN 5 THEN 'fast' WHEN 6 THEN 'priority' WHEN 7 THEN 'flex' WHEN 8 THEN 'ultrafast' END,
       n=9, n=10, (n=11)::int, (n=12)::int, (n=13)::int, (n=14)::int, CASE WHEN n=11 THEN '1K' END
FROM generate_series(1,14) AS n;`)
	ctx := context.Background()
	asOf := time.Date(2026, 8, 12, 10, 30, 0, 0, time.UTC)
	repo := NewPlazaUsageRepository(db)
	batch, err := repo.ReadPlazaUsage(ctx, "openai", "alias", map[int64]int64{42: 0, 41: 0}, asOf)
	require.NoError(t, err)
	require.Len(t, batch, 2)
	require.Equal(t, [6]float64{7, 0, 0, 2, 0, 0}, batch[41].Recent.Parts)
	require.Equal(t, [6]float64{32, 3, 20, 39, 10, 6}, batch[42].Recent.Parts)
	require.Equal(t, 3, batch[42].Hours[23].Requests)
	other, err := repo.ReadPlazaUsage(ctx, "gemini", "alias", map[int64]int64{42: 0}, asOf)
	require.NoError(t, err)
	require.Equal(t, int64(777), other[42].Recent.Tokens)

	// Ordinary records can still fall outside today's first tier. Group 41 has a
	// nine-token prompt; the three prompts served by 42 contain 55, 37 and 15
	// tokens, including the read and normalized write buckets but not output.
	for _, tc := range []struct{ cap41, cap42, want41, want42 int64 }{
		{8, 55, 0, 110}, // output is billed, but cannot move a prompt to the next tier
		{9, 54, 9, 52},  // 30m + 12h and cached reads must all count
		{0, 36, 9, 15},  // 1h is included even when 5m/1h detail is partial
		{0, 14, 9, 0},   // 5m + 1h can recover a missing creation total
	} {
		bounded, err := repo.ReadPlazaUsage(ctx, "openai", "alias", map[int64]int64{41: tc.cap41, 42: tc.cap42}, asOf)
		require.NoError(t, err)
		require.Equal(t, tc.want41, bounded[41].Recent.Tokens, "group 41 at %d", tc.cap41)
		require.Equal(t, tc.want42, bounded[42].Recent.Tokens, "group 42 at %d", tc.cap42)
		require.Equal(t, tc.want42, bounded[42].Hours[23].Tokens, "hour at %d", tc.cap42)
	}

	// A UTC control row still covers the same instants when the app uses Shanghai.
	review29Exec(t, db, `UPDATE usage_stats_repair_control SET timezone_name='UTC' WHERE id=1;`)
	acrossZones, err := repo.ReadPlazaUsage(ctx, "openai", "alias", map[int64]int64{42: 0, 41: 0}, asOf)
	require.NoError(t, err)
	require.Equal(t, batch, acrossZones)

	// Quarantine from the prior Shanghai zone still cuts the safe suffix.
	review29Exec(t, db, `UPDATE usage_stats_repair_days SET state='quarantine' WHERE day_start='2026-08-05 00:00+08';`)
	batch, err = repo.ReadPlazaUsage(ctx, "openai", "alias", map[int64]int64{42: 0, 41: 0}, asOf)
	require.NoError(t, err)
	require.NotContains(t, batch, int64(41))
	require.Equal(t, 3, batch[42].Recent.Requests)

	// Even when an omitted row belongs to another group, its hour is incomplete.
	// Equal timestamps must break ties by id, never by the token count or group.
	review29Exec(t, db, `INSERT INTO usage_logs(user_id,api_key_id,account_id,group_id,model,created_at,input_tokens)
SELECT 42,42,42,CASE WHEN n IN (2,50002) THEN 43 ELSE 41 END,'busy','2026-08-12 10:22Z',
       CASE WHEN n <= 2 THEN 888 ELSE 1 END FROM generate_series(1,50002) AS n ORDER BY n;
ANALYZE usage_logs;`)
	batch, err = repo.ReadPlazaUsage(ctx, "openai", "busy", map[int64]int64{41: 0}, asOf)
	require.NoError(t, err)
	require.Len(t, batch, 1)
	require.Equal(t, int64(49_999), batch[41].Recent.Tokens)
	require.Zero(t, batch[41].Hours[23].Requests)

	review29Exec(t, db, `UPDATE usage_stats_repair_control SET raw_safe_from='2026-08-12 10:05Z';`)
	batch, err = repo.ReadPlazaUsage(ctx, "openai", "alias", map[int64]int64{42: 0}, asOf)
	require.NoError(t, err)
	require.Equal(t, 1, batch[42].Recent.Requests)
	require.Zero(t, batch[42].Hours[23].Requests)

	// A quarantine in neither the app nor control zone can cover the whole tail.
	review29Exec(t, db, `INSERT INTO usage_stats_repair_days(timezone_name,day_start,day_end,generation,state)
VALUES('America/Los_Angeles','2026-08-12 00:00-07','2026-08-13 00:00-07',1,'quarantine');`)
	batch, err = repo.ReadPlazaUsage(ctx, "openai", "alias", map[int64]int64{42: 0}, asOf)
	require.NoError(t, err)
	require.Empty(t, batch)

	// A missing control row is a source error, not an empty model.
	review29Exec(t, db, `DELETE FROM usage_stats_repair_control WHERE id=1;`)
	batch, err = repo.ReadPlazaUsage(ctx, "openai", "alias", map[int64]int64{42: 0}, asOf)
	require.ErrorContains(t, err, "missing usage statistics repair control")
	require.Nil(t, batch)
}
