package repository

import (
	"context"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestOpsProbeBatchAndEmptyStats(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	repo := NewOpsRepository(db)
	ctx := context.Background()
	now := time.Now().UTC()
	group := int64(42)
	mock.ExpectExec("INSERT INTO ops_probe_events").WithArgs(
		now, group, "chat", false, "greeting", "mark", "observe", "r1", 1,
		now, group, "responses", true, "compact", "block", "group", "r1", 2,
	).WillReturnResult(sqlmock.NewResult(2, 2))
	require.NoError(t, repo.BatchInsertProbeEvents(ctx, []*service.OpsProbeEvent{
		{CreatedAt: now, GroupID: group, Protocol: "chat", Rule: "greeting", Action: "mark", Source: "observe", RequestID: "r1", Turn: 1},
		{CreatedAt: now, GroupID: group, Protocol: "responses", Stream: true, Rule: "compact", Action: "block", Source: "group", RequestID: "r1", Turn: 2},
	}))
	mock.ExpectQuery(`FROM ops_probe_events WHERE created_at >= \$1 AND created_at < \$2 AND group_id = \$3`).WithArgs(now, now.Add(time.Hour), group).WillReturnRows(sqlmock.NewRows([]string{"bucket", "group_id", "protocol", "stream", "rule", "blocked", "marked"}))
	got, err := repo.GetProbeStats(ctx, &service.OpsProbeFilter{StartTime: now, EndTime: now.Add(time.Hour), GroupID: &group})
	require.NoError(t, err)
	require.Equal(t, []service.OpsProbeStatsItem{}, got)
	require.NoError(t, mock.ExpectationsWereMet())
}
