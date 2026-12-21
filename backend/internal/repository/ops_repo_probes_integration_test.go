//go:build integration

package repository

import (
	"context"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestOpsProbeStatsIntegration(t *testing.T) {
	ctx := context.Background()
	repo := NewOpsRepository(integrationDB)
	start := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	end := start.Add(2 * time.Hour)
	group := int64(424242)
	t.Cleanup(func() {
		_, err := integrationDB.ExecContext(ctx, "DELETE FROM ops_probe_events WHERE request_id = $1", "ops_probe_integration")
		require.NoError(t, err)
	})
	batch := []*service.OpsProbeEvent{
		{CreatedAt: start.Add(-time.Second), GroupID: group, Protocol: "chat", Rule: "greeting", Action: "block"},
		{CreatedAt: start, GroupID: group, Protocol: "chat", Rule: "greeting", Action: "block"},
		{CreatedAt: start.Add(time.Minute), GroupID: group, Protocol: "chat", Rule: "greeting", Action: "mark"},
		{CreatedAt: start, GroupID: group, Protocol: "chat", Stream: true, Rule: "greeting", Action: "mark"},
		{CreatedAt: start, GroupID: group, Protocol: "responses", Rule: "greeting", Action: "block"},
		{CreatedAt: start, GroupID: group, Protocol: "chat", Rule: "challenge", Action: "block"},
		{CreatedAt: start.Add(time.Hour), GroupID: group, Protocol: "chat", Rule: "greeting", Action: "block"},
		{CreatedAt: end, GroupID: group, Protocol: "chat", Rule: "greeting", Action: "block"},
		{CreatedAt: start, GroupID: group + 1, Protocol: "chat", Rule: "greeting", Action: "block"},
	}
	for i, event := range batch {
		event.Source = "group"
		event.RequestID = "ops_probe_integration"
		event.Turn = i + 1
	}
	require.NoError(t, repo.BatchInsertProbeEvents(ctx, batch))
	filter := &service.OpsProbeFilter{StartTime: start, EndTime: end, GroupID: &group}
	got, err := repo.GetProbeStats(ctx, filter)
	require.NoError(t, err)
	require.ElementsMatch(t, []service.OpsProbeStatsItem{
		{Bucket: start, GroupID: group, Protocol: "chat", Rule: "greeting", Blocked: 1, Marked: 1},
		{Bucket: start, GroupID: group, Protocol: "chat", Stream: true, Rule: "greeting", Marked: 1},
		{Bucket: start, GroupID: group, Protocol: "responses", Rule: "greeting", Blocked: 1},
		{Bucket: start, GroupID: group, Protocol: "chat", Rule: "challenge", Blocked: 1},
		{Bucket: start.Add(time.Hour), GroupID: group, Protocol: "chat", Rule: "greeting", Blocked: 1},
	}, got)
	filter.GroupID = nil
	got, err = repo.GetProbeStats(ctx, filter)
	require.NoError(t, err)
	require.Len(t, got, 6)
}
