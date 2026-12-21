package service

import (
	"context"
	"time"
)

// OpsProbeEvent contains only decision metadata. Never attach request bodies or credentials.
type OpsProbeEvent struct {
	CreatedAt time.Time
	GroupID   int64
	Protocol  string
	Stream    bool
	Rule      string
	Action    string
	Source    string
	RequestID string
	Turn      int
}

type OpsProbeFilter struct {
	StartTime time.Time
	EndTime   time.Time
	GroupID   *int64
}

type OpsProbeStatsItem struct {
	Bucket   time.Time `json:"bucket"`
	GroupID  int64     `json:"group_id"`
	Protocol string    `json:"protocol"`
	Stream   bool      `json:"stream"`
	Rule     string    `json:"rule"`
	Blocked  int64     `json:"blocked"`
	Marked   int64     `json:"marked"`
}

func (s *OpsService) BatchInsertProbeEvents(ctx context.Context, events []*OpsProbeEvent) error {
	if len(events) == 0 || !s.IsMonitoringEnabled(ctx) {
		return nil
	}
	return s.opsRepo.BatchInsertProbeEvents(ctx, events)
}

func (s *OpsService) GetProbeStats(ctx context.Context, filter *OpsProbeFilter) ([]OpsProbeStatsItem, error) {
	return s.opsRepo.GetProbeStats(ctx, filter)
}
