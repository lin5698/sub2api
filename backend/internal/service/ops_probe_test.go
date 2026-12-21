package service

import (
	"context"
	"errors"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

func TestOpsProbeBatchMonitoringAndErrors(t *testing.T) {
	ctx := context.Background()
	events := []*OpsProbeEvent{{Action: "mark"}}
	calls := 0
	failure := errors.New("write failed")
	svc := &OpsService{cfg: &config.Config{}, opsRepo: &opsRepoMock{
		BatchInsertProbeEventsFn: func(_ context.Context, got []*OpsProbeEvent) error {
			calls++
			require.Equal(t, events, got)
			return failure
		},
	}}
	require.NoError(t, svc.BatchInsertProbeEvents(ctx, events))
	svc.cfg.Ops.Enabled = true
	require.NoError(t, svc.BatchInsertProbeEvents(ctx, nil))
	require.Zero(t, calls)
	require.ErrorIs(t, svc.BatchInsertProbeEvents(ctx, events), failure)
	require.Equal(t, 1, calls)
}

func TestOpsProbeCleanupUsesErrorLogRetention(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	svc := &OpsCleanupService{db: db, cfg: &config.Config{}}
	svc.effective.ErrorLogRetentionDays = 7
	svc.effective.SystemLogRetentionDays = -1
	svc.effective.MinuteMetricsRetentionDays = -1
	svc.effective.HourlyMetricsRetentionDays = -1
	mock.MatchExpectationsInOrder(false)
	for _, table := range []string{"ops_error_logs", "ops_ingress_reject_aggregates", "ops_alert_events", "ops_probe_events"} {
		mock.ExpectExec("DELETE FROM "+table+" WHERE id IN").WithArgs(sqlmock.AnyArg(), opsCleanupBatchSize).WillReturnResult(sqlmock.NewResult(0, 0))
	}
	_, err = svc.runCleanupOnce(context.Background())
	require.NoError(t, err)
	require.NoError(t, mock.ExpectationsWereMet())
}
