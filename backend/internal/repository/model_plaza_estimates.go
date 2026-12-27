package repository

import (
	"context"
	"database/sql"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/lib/pq"
)

type plazaUsageRepository struct{ db *sql.DB }

func NewPlazaUsageRepository(db *sql.DB) service.PlazaUsageRepository {
	return &plazaUsageRepository{db: db}
}

const plazaCandidateLimit = 50_000

// Migration 226 indexes the exact requested-model expression and descending order.
// Limit candidates *before* platform/group filtering: even an empty group must not
// scan an entire busy model. The extra row locates a possibly incomplete hour.
// Only the contiguous, non-quarantined suffix of retained history is eligible.
// Unlike daily rollups, this window compares absolute TIMESTAMPTZ instants:
// honor the raw boundary and quarantines from every zone, even after a change.
const plazaUsageSQL = `
WITH coverage AS (
    SELECT GREATEST(raw_safe_from, $1, (
        SELECT MAX(day_end) FROM usage_stats_repair_days
        WHERE state='quarantine' AND day_start < $2 AND day_end > $1
    )) AS safe_from
    FROM usage_stats_repair_control WHERE id=1
), candidates AS (
    SELECT COALESCE(served_group_id, group_id) AS group_id, account_id, created_at, id,
           input_tokens, output_tokens, cache_read_tokens, cache_creation_tokens,
           cache_creation_5m_tokens, cache_creation_1h_tokens,
           cache_creation_30m_tokens, cache_creation_12h_tokens,
           request_type IN (0,1,2,3) AND NOT is_probe AND NOT long_context_billing_applied
               AND COALESCE(billing_mode,'') IN ('','token') AND COALESCE(billing_tier,'')=''
               AND LOWER(BTRIM(COALESCE(service_tier,''))) IN ('','default','standard','auto','scale')
               AND COALESCE(image_count,0)=0 AND video_count=0
               AND image_input_tokens=0 AND image_output_tokens=0 AS ordinary
    FROM usage_logs
    WHERE COALESCE(NULLIF(BTRIM(requested_model), ''), model)=$3
      AND created_at >= $1 AND created_at < $2
    ORDER BY created_at DESC, id DESC LIMIT $6
), recent AS (
    SELECT *, ROW_NUMBER() OVER (ORDER BY created_at DESC, id DESC) AS pos FROM candidates
)
SELECT ul.pos, ul.group_id, ul.created_at, ul.input_tokens, ul.output_tokens, ul.cache_read_tokens,
       ul.cache_creation_tokens, ul.cache_creation_5m_tokens, ul.cache_creation_1h_tokens,
       ul.cache_creation_30m_tokens, ul.cache_creation_12h_tokens
FROM recent ul
JOIN groups g ON g.id=ul.group_id
LEFT JOIN accounts a ON a.id=ul.account_id
WHERE ul.pos < $6 AND ul.ordinary AND ul.group_id=ANY($4) AND ` + channelMonitorV2PlatformSQL + `=$5
  AND ul.created_at >= (SELECT safe_from FROM coverage)
UNION ALL
-- Only a cutoff marker, never an out-of-scope sample, leaves the database.
SELECT $6, 0, GREATEST(safe_from - INTERVAL '1 microsecond', (SELECT created_at FROM recent WHERE pos=$6)),
       0, 0, 0, 0, 0, 0, 0, 0 FROM coverage
ORDER BY pos`

func (r *plazaUsageRepository) ReadPlazaUsage(ctx context.Context, platform, model string, scope map[int64]int64, asOf time.Time) (map[int64]service.PlazaUsageSnapshot, error) {
	if len(scope) == 0 {
		return map[int64]service.PlazaUsageSnapshot{}, nil
	}
	groupIDs := slices.Sorted(maps.Keys(scope))
	rows, err := r.db.QueryContext(ctx, plazaUsageSQL, asOf.Add(-7*24*time.Hour), asOf, model, pq.Array(groupIDs), platform, plazaCandidateLimit+1)
	if err != nil {
		return nil, fmt.Errorf("read model plaza usage: %w", err)
	}
	defer func() { _ = rows.Close() }() // rows.Err reports close errors after iteration.
	acc := service.NewPlazaUsageAccumulator(asOf)
	var cutoff time.Time
	for rows.Next() {
		var s service.PlazaUsageSample
		var pos, short5, short30 int64
		if err := rows.Scan(&pos, &s.GroupID, &s.CreatedAt, &s.Input, &s.Output, &s.Read,
			&s.Write, &short5, &s.Write1h, &short30, &s.Write12h); err != nil {
			return nil, fmt.Errorf("scan model plaza usage: %w", err)
		}
		if pos > plazaCandidateLimit {
			cutoff = s.CreatedAt
			continue
		}
		if !normalizePlazaSample(&s, short5, short30) {
			continue
		}
		// Native and custom higher tiers need not set long_context_billing_applied.
		// Compare the full prompt, never output tokens, to this group's first tier.
		prompt := s.Input + s.Read + s.Write + s.Write1h + s.Write12h
		if limit := scope[s.GroupID]; limit != 0 && prompt > limit {
			continue
		}
		acc.Add(s)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate model plaza usage: %w", err)
	}
	if cutoff.IsZero() {
		return nil, fmt.Errorf("read model plaza usage: missing usage statistics repair control")
	}
	acc.MarkTruncated(cutoff)
	return acc.Snapshots(), nil
}

// Failure placeholders have no tokens. Do not use actual_cost: successful
// requests in free groups and simple mode can also have a zero charge.
func normalizePlazaSample(s *service.PlazaUsageSample, short5, short30 int64) bool {
	if min(s.Input, s.Output, s.Read, s.Write, short5, s.Write1h, short30, s.Write12h) < 0 {
		return false
	}
	// OpenAI's 30m/12h split is exhaustive; Anthropic's 5m/1h detail
	// may be partial. Never combine incompatible or contradictory splits.
	if short30+s.Write12h > 0 {
		if short30+s.Write12h != s.Write || short5+s.Write1h > 0 {
			return false
		}
	} else if s.Write == 0 {
		s.Write = short5 + s.Write1h
	} else if short5+s.Write1h > s.Write {
		return false
	}
	s.Write -= s.Write1h + s.Write12h
	return s.Input+s.Output+s.Read+s.Write+s.Write1h+s.Write12h > 0
}
