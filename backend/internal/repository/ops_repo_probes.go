package repository

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

func (r *opsRepository) BatchInsertProbeEvents(ctx context.Context, events []*service.OpsProbeEvent) error {
	var query strings.Builder
	_, _ = query.WriteString(`INSERT INTO ops_probe_events
  (created_at, group_id, protocol, stream, rule, action, source, request_id, turn) VALUES `)
	args := make([]any, 0, len(events)*9)
	for i, e := range events {
		if i > 0 {
			_ = query.WriteByte(',')
		}
		n := len(args)
		fmt.Fprintf(&query, "($%d,$%d,$%d,$%d,$%d,$%d,$%d,$%d,$%d)", n+1, n+2, n+3, n+4, n+5, n+6, n+7, n+8, n+9)
		args = append(args, e.CreatedAt.UTC(), e.GroupID, e.Protocol, e.Stream, e.Rule, e.Action, e.Source, e.RequestID, e.Turn)
	}
	_, err := r.db.ExecContext(ctx, query.String(), args...)
	return err
}

func (r *opsRepository) GetProbeStats(ctx context.Context, filter *service.OpsProbeFilter) (items []service.OpsProbeStatsItem, err error) {
	query := `
SELECT date_trunc('hour', created_at, 'UTC') AS bucket, group_id, protocol, stream, rule,
       COUNT(*) FILTER (WHERE action = 'block'), COUNT(*) FILTER (WHERE action = 'mark')
FROM ops_probe_events
WHERE created_at >= $1 AND created_at < $2`
	args := []any{filter.StartTime.UTC(), filter.EndTime.UTC()}
	if filter.GroupID != nil {
		query += " AND group_id = $3"
		args = append(args, *filter.GroupID)
	}
	query += `
GROUP BY bucket, group_id, protocol, stream, rule
ORDER BY bucket DESC, group_id, protocol, stream, rule`
	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()

	items = make([]service.OpsProbeStatsItem, 0)
	for rows.Next() {
		var item service.OpsProbeStatsItem
		if err := rows.Scan(&item.Bucket, &item.GroupID, &item.Protocol, &item.Stream, &item.Rule, &item.Blocked, &item.Marked); err != nil {
			return nil, err
		}
		item.Bucket = item.Bucket.UTC()
		items = append(items, item)
	}
	return items, rows.Err()
}
