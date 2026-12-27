package repository

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/timezone"
	"github.com/Wei-Shaw/sub2api/internal/pkg/usagestats"
)

// UsageDayRequest selects a single operation. Only apply and rollback may write.
type UsageDayRequest struct {
	WindowStart, WindowEnd time.Time
	Mode                   string
	Plan                   *UsageDayPlan
	ExpectedFingerprint    string
	Execute                bool
	Operator               string
	AuditID                int64
}

// UsageDayPlan binds review decisions to one version of one closed civil day.
type UsageDayPlan struct {
	Date       string             `json:"date"`
	Timezone   string             `json:"timezone"`
	Generation int64              `json:"generation"`
	Decisions  []UsageDayDecision `json:"decisions"`
}

type UsageDayDecision struct {
	RequestFingerprint string    `json:"request_fingerprint,omitempty"`
	RequestID          string    `json:"request_id"`
	APIKeyID           int64     `json:"api_key_id"`
	Kind               string    `json:"kind"`
	CreatedAt          time.Time `json:"created_at"`
	Model              string    `json:"model,omitempty"`
	Tokens             int64     `json:"tokens,omitempty"`
	TotalCost          string    `json:"total_cost,omitempty"`
	ActualCost         string    `json:"actual_cost,omitempty"`
	Resolution         string    `json:"resolution"`
	EvidencePath       string    `json:"evidence_path"`
	EvidenceSHA256     string    `json:"evidence_sha256"`
}

// Monetary totals stay in PostgreSQL decimal form throughout review and publication.
type UsageDayTotals struct {
	Requests    int64  `json:"requests"`
	Tokens      int64  `json:"tokens"`
	TotalCost   string `json:"total_cost"`
	ActualCost  string `json:"actual_cost"`
	AccountCost string `json:"account_cost"`
}

type UsageDayDifferences struct {
	Hours       int64 `json:"hours"`
	Days        int64 `json:"days"`
	HourlyUsers int64 `json:"hourly_users"`
	DailyUsers  int64 `json:"daily_users"`
	Groups      int64 `json:"groups"`
}

type UsageDayReport struct {
	WindowTotals         *UsageDayTotals                     `json:"window_totals,omitempty"`
	ProjectedDifferences *UsageDayDifferences                `json:"projected_differences,omitempty"`
	VerifiedTotals       *usagestats.DashboardVerifiedTotals `json:"verified_totals,omitempty"`
	Date                 string                              `json:"date"`
	Timezone             string                              `json:"timezone"`
	State                string                              `json:"state"`
	Reason               string                              `json:"reason_code"`
	Generation           int64                               `json:"generation"`
	AppliedGeneration    int64                               `json:"applied_generation"`
	ControlGeneration    int64                               `json:"control_generation"`
	Quarantines          []UsageDayQuarantine                `json:"quarantines,omitempty"`
	MissingLogs          int                                 `json:"missing_logs"`
	MissingDedup         int                                 `json:"missing_dedup"`
	Current              UsageDayTotals                      `json:"current"`
	Differences          UsageDayDifferences                 `json:"differences"`
	Projected            *UsageDayTotals                     `json:"projected,omitempty"`
	Plan                 *UsageDayPlan                       `json:"plan,omitempty"`
	Fingerprint          string                              `json:"fingerprint,omitempty"`
	AuditID              int64                               `json:"audit_id,omitempty"`
}

type UsageDayQuarantine struct {
	Start  time.Time `json:"start_time"`
	End    time.Time `json:"end_time"`
	Reason string    `json:"reason_code"`
}

func rollbackUsageDay(tx *sql.Tx, err *error) {
	if rollbackErr := tx.Rollback(); rollbackErr != nil && !errors.Is(rollbackErr, sql.ErrTxDone) {
		*err = errors.Join(*err, rollbackErr)
	}
}

// ReconcileUsageDay only certifies billing gaps after explicit per-key review.
// Day acceptance at a retention boundary is a different, weaker operation.
func ReconcileUsageDay(ctx context.Context, db *sql.DB, day time.Time, req UsageDayRequest) (report UsageDayReport, err error) {
	if day.Location().String() != timezone.Name() || !day.Equal(timezone.StartOfDay(day)) {
		return report, errors.New("date must be the start of a day in the configured timezone")
	}

	write := req.Mode == "apply" || req.Mode == "rollback"
	if !write && req.Mode != "audit" && req.Mode != "preview" && req.Mode != "verify" {
		return report, errors.New("unknown reconciliation operation")
	}
	if req.Execute != write || (write && strings.TrimSpace(req.Operator) == "") {
		return report, errors.New("only apply and rollback require execute and an operator")
	}
	end := timezone.CalendarDayStart(day, 1)
	var additions string
	if req.Mode == "preview" || req.Mode == "apply" {
		additions, err = req.Plan.loadEvidence(day, end)
		if err != nil {
			return report, err
		}
	}
	opts := &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: !write}
	tx, err := db.BeginTx(ctx, opts)
	if err != nil {
		return report, err
	}
	defer rollbackUsageDay(tx, &err)
	if write {
		if err := lockUsageDay(ctx, tx, day); err != nil {
			return report, err
		}
	}
	if _, err := tx.ExecContext(ctx, `SELECT set_config('TimeZone',$1,true)`, timezone.Name()); err != nil {
		return report, err
	}
	report.Date, report.Timezone = day.Format(time.DateOnly), timezone.Name()
	if err := report.read(ctx, tx, day, end); err != nil {
		return report, err
	}
	switch req.Mode {
	case "verify", "rollback":
		err = report.checkPublication(ctx, tx, day, end, req)
	default:
		if report.State != "quarantine" || report.Reason != "billing_usage_gap" {
			return report, errors.New("date is not quarantined for billing_usage_gap")
		}
		if req.Mode == "audit" {
			err = report.readQuarantines(ctx, tx)
		} else {
			if err := report.preview(ctx, tx, day, end, req.Plan, additions); err != nil {
				return report, err
			}
			if req.Mode == "apply" {
				if report.Fingerprint != req.ExpectedFingerprint {
					return report, errors.New("preview fingerprint mismatch")
				}
				err = report.apply(ctx, tx, day, end, req, additions)
			}
		}
	}
	if err != nil {
		return report, err
	}
	return report, tx.Commit()
}

func (report *UsageDayReport) readQuarantines(ctx context.Context, tx *sql.Tx) (err error) {
	rows, err := tx.QueryContext(ctx, `SELECT day_start,day_end,reason_code FROM usage_stats_repair_days WHERE state='quarantine' ORDER BY day_start`)
	if err != nil {
		return err
	}
	defer func() {
		if closeErr := rows.Close(); closeErr != nil {
			err = errors.Join(err, closeErr)
		}
	}()
	for rows.Next() {
		var q UsageDayQuarantine
		if err := rows.Scan(&q.Start, &q.End, &q.Reason); err != nil {
			return err
		}
		report.Quarantines = append(report.Quarantines, q)
	}
	return rows.Err()
}

func (r *UsageDayReport) read(ctx context.Context, tx *sql.Tx, day, end time.Time) (err error) {
	err = tx.QueryRowContext(ctx, `SELECT d.state,d.reason_code,d.generation,d.applied_generation,c.generation
  FROM usage_stats_repair_control c JOIN usage_stats_repair_days d USING(timezone_name)
  WHERE c.id=1 AND c.timezone_name=$1 AND d.day_start=$2 AND d.day_end=$3
    AND c.raw_safe_from <= d.day_start AND d.day_end <= CURRENT_TIMESTAMP
    AND NOT EXISTS (SELECT FROM usage_stats_repair_days q
        WHERE q.state='quarantine' AND q.day_start < $3 AND q.day_end > $2
          AND (q.timezone_name,q.day_start)<>(d.timezone_name,d.day_start))`, r.Timezone, day, end).Scan(
		&r.State, &r.Reason, &r.Generation, &r.AppliedGeneration, &r.ControlGeneration)
	if errors.Is(err, sql.ErrNoRows) {
		return errors.New("date is not an eligible closed day in the configured timezone and raw coverage")
	}
	if err != nil {
		return err
	}
	r.Plan = &UsageDayPlan{Date: r.Date, Timezone: r.Timezone, Generation: r.Generation, Decisions: []UsageDayDecision{}}
	r.MissingLogs, r.MissingDedup = 0, 0
	// Limit only the driving side to the chosen day. A settlement and its log
	// can straddle midnight, and dedup keys may have moved to the archive.
	rows, err := tx.QueryContext(ctx, `WITH charges AS (
   SELECT request_id,api_key_id,created_at,request_fingerprint FROM usage_billing_dedup WHERE created_at >= $1 AND created_at < $2
   UNION SELECT request_id,api_key_id,created_at,request_fingerprint FROM usage_billing_dedup_archive WHERE created_at >= $1 AND created_at < $2
  ) SELECT c.request_id,c.api_key_id,'missing_log',c.created_at,c.request_fingerprint,'',0,'',''
    FROM charges c WHERE NOT EXISTS (SELECT FROM usage_logs l WHERE (l.request_id,l.api_key_id)=(c.request_id,c.api_key_id))
  UNION ALL SELECT l.request_id,l.api_key_id,'missing_dedup',l.created_at,'',l.model,
    l.input_tokens::bigint+l.output_tokens+l.cache_creation_tokens+l.cache_read_tokens,l.total_cost::text,l.actual_cost::text
    FROM usage_logs l WHERE l.created_at >= $1 AND l.created_at < $2
    AND NOT EXISTS (SELECT FROM usage_billing_dedup c WHERE (c.request_id,c.api_key_id)=(l.request_id,l.api_key_id))
    AND NOT EXISTS (SELECT FROM usage_billing_dedup_archive c WHERE (c.request_id,c.api_key_id)=(l.request_id,l.api_key_id))
  ORDER BY 2,1`, day, end)
	if err != nil {
		return err
	}
	defer func() {
		if closeErr := rows.Close(); closeErr != nil {
			err = errors.Join(err, closeErr)
		}
	}()
	for rows.Next() {
		d := UsageDayDecision{Resolution: "unresolved"}
		var id sql.NullString
		if err := rows.Scan(&id, &d.APIKeyID, &d.Kind, &d.CreatedAt, &d.RequestFingerprint, &d.Model, &d.Tokens, &d.TotalCost, &d.ActualCost); err != nil {
			return err
		}
		d.RequestID = id.String // A missing historical ID remains visible and cannot be certified by key.
		if d.Kind == "missing_log" {
			r.MissingLogs++
		} else {
			r.MissingDedup++
		}
		r.Plan.Decisions = append(r.Plan.Decisions, d)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if err := r.Current.read(ctx, tx, day, end, "[]"); err != nil {
		return err
	}
	return r.Differences.read(ctx, tx, day, end, "[]")
}

func (v *UsageDayTotals) read(ctx context.Context, tx *sql.Tx, day, end time.Time, additions string) error {
	return tx.QueryRowContext(ctx, `WITH source AS (
    SELECT input_tokens,output_tokens,cache_creation_tokens,cache_read_tokens,total_cost,actual_cost,account_stats_cost,account_rate_multiplier
       FROM usage_logs WHERE created_at >= $1 AND created_at < $2
    UNION ALL SELECT input_tokens,output_tokens,cache_creation_tokens,cache_read_tokens,total_cost,actual_cost,account_stats_cost,account_rate_multiplier
       FROM jsonb_populate_recordset(NULL::usage_logs,$3::jsonb)
  ) SELECT COUNT(*),COALESCE(SUM(input_tokens::bigint+output_tokens+cache_creation_tokens+cache_read_tokens),0),
     COALESCE(SUM(total_cost),0)::numeric(20,10)::text, COALESCE(SUM(actual_cost),0)::numeric(20,10)::text,
     COALESCE(SUM(COALESCE(account_stats_cost,total_cost)*COALESCE(account_rate_multiplier,1)),0)::numeric(20,10)::text FROM source`,
		day, end, additions).Scan(&v.Requests, &v.Tokens, &v.TotalCost, &v.ActualCost, &v.AccountCost)
}

// Compare each bucket directly to raw observations. Rounding hourly monetary
// amounts before summing would make the daily control incorrect. User sets
// are compared by membership, not just by their cardinality.
func (d *UsageDayDifferences) read(ctx context.Context, tx *sql.Tx, day, end time.Time, additions string) error {
	return tx.QueryRowContext(ctx, `WITH logs AS MATERIALIZED (
  SELECT date_trunc('hour',created_at,$3) AS hour,
    user_id,group_id,input_tokens,output_tokens,cache_creation_tokens,cache_read_tokens,is_probe,
    total_cost,actual_cost,account_stats_cost,account_rate_multiplier,duration_ms
  FROM (
   SELECT * FROM usage_logs WHERE created_at >= $1 AND created_at < $2
   UNION ALL SELECT * FROM jsonb_populate_recordset(NULL::usage_logs,$4::jsonb)
  ) source
 ), expected AS (
  SELECT GROUPING(hour)=1 AS daily,COALESCE(hour,$1) AS bucket_start,COUNT(*) AS total_requests,
    COALESCE(SUM(input_tokens),0) AS input_tokens,COALESCE(SUM(output_tokens),0) AS output_tokens,
    COALESCE(SUM(cache_creation_tokens),0) AS cache_creation_tokens,COALESCE(SUM(cache_read_tokens),0) AS cache_read_tokens,
    COALESCE(SUM(cache_read_tokens) FILTER(WHERE is_probe),0) AS probe_read_tokens,
    COALESCE(SUM(input_tokens::bigint+cache_creation_tokens+cache_read_tokens) FILTER(WHERE is_probe),0) AS probe_prompt_tokens,
    COALESCE(SUM(total_cost),0) AS total_cost,COALESCE(SUM(actual_cost),0) AS actual_cost,
    COALESCE(SUM(COALESCE(account_stats_cost,total_cost)*COALESCE(account_rate_multiplier,1)),0)::numeric(20,10) AS account_cost,
    COALESCE(SUM(duration_ms),0) AS total_duration_ms,COUNT(DISTINCT user_id) AS active_users
  FROM logs GROUP BY GROUPING SETS ((hour),())
 ), actual AS (
   SELECT false AS daily, h.bucket_start, to_jsonb(h)-'computed_at' AS metrics FROM usage_dashboard_hourly h WHERE h.bucket_start >= $1 AND h.bucket_start < $2
   UNION ALL SELECT true, $1, (to_jsonb(d)-'computed_at'-'bucket_date') || jsonb_build_object('bucket_start',$1::timestamptz)
     FROM usage_dashboard_daily d WHERE d.bucket_date=$1::date
 ), mismatches AS (
   SELECT daily FROM expected e FULL JOIN actual a USING(daily,bucket_start) WHERE to_jsonb(e)-'daily' IS DISTINCT FROM a.metrics
 ), users_hour AS (
   SELECT DISTINCT hour AS bucket_start,user_id FROM logs
 ), users_day AS (
   SELECT DISTINCT user_id FROM logs
 ), groups AS (
   SELECT group_id,SUM(actual_cost) AS actual_cost FROM logs WHERE group_id IS NOT NULL GROUP BY group_id
 ) SELECT COUNT(*) FILTER(WHERE NOT daily),COUNT(*) FILTER(WHERE daily),
  (SELECT COUNT(*) FROM users_hour e FULL JOIN
   (SELECT * FROM usage_dashboard_hourly_users WHERE bucket_start >= $1 AND bucket_start < $2) a USING(bucket_start,user_id)
   WHERE e.user_id IS NULL OR a.user_id IS NULL),
  (SELECT COUNT(*) FROM users_day e FULL JOIN
   (SELECT * FROM usage_dashboard_daily_users WHERE bucket_date=$1::date) a USING(user_id)
   WHERE e.user_id IS NULL OR a.user_id IS NULL),
  (SELECT COUNT(*) FROM groups e FULL JOIN
   (SELECT * FROM usage_group_daily_rollups WHERE bucket_date=$1::date) a USING(group_id)
   WHERE e.actual_cost IS DISTINCT FROM a.actual_cost)
 FROM mismatches`, day, end, timezone.Name(), additions).Scan(&d.Hours, &d.Days, &d.HourlyUsers, &d.DailyUsers, &d.Groups)
}

// Retain the bytes that passed review, so an evidence change cannot affect the
// insert between digest validation and publication. Never parse money as floats.
func (p *UsageDayPlan) loadEvidence(day, end time.Time) (string, error) {
	if p == nil || p.Date != day.Format(time.DateOnly) || p.Timezone != timezone.Name() || p.Decisions == nil {
		return "", errors.New("missing or mismatched reconciliation plan")
	}
	additions := make([]json.RawMessage, 0)
	for i, d := range p.Decisions {
		validResolution := (d.Kind == "missing_log" && (d.Resolution == "restore_log" || d.Resolution == "no_usage")) ||
			(d.Kind == "missing_dedup" && d.Resolution == "confirm_log")
		if strings.TrimSpace(d.RequestID) == "" || !validResolution {
			return "", fmt.Errorf("decision %d: missing request key or invalid resolution", i+1)
		}
		info, err := os.Stat(d.EvidencePath)
		if err != nil {
			return "", fmt.Errorf("decision %d: stat evidence: %w", i+1, err)
		}
		if !info.Mode().IsRegular() {
			return "", fmt.Errorf("decision %d: expected a regular evidence file", i+1)
		}
		raw, err := os.ReadFile(d.EvidencePath)
		if err != nil {
			return "", fmt.Errorf("decision %d: read evidence: %w", i+1, err)
		}
		if fmt.Sprintf("%x", sha256.Sum256(raw)) != d.EvidenceSHA256 {
			return "", fmt.Errorf("decision %d: evidence digest mismatch", i+1)
		}
		var evidence struct {
			RequestID  string          `json:"request_id"`
			APIKeyID   int64           `json:"api_key_id"`
			Resolution string          `json:"resolution"`
			SourceRef  string          `json:"source_ref"`
			Log        json.RawMessage `json:"log"`
		}
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&evidence); err != nil {
			return "", fmt.Errorf("decision %d: invalid evidence: %w", i+1, err)
		}
		if dec.Decode(new(any)) != io.EOF || evidence.RequestID != d.RequestID || evidence.APIKeyID != d.APIKeyID || evidence.Resolution != d.Resolution || strings.TrimSpace(evidence.SourceRef) == "" || (evidence.Log != nil) != (d.Resolution == "restore_log") {
			return "", fmt.Errorf("decision %d: evidence does not match decision", i+1)
		}
		if d.Resolution != "restore_log" {
			continue
		}
		var log struct {
			RequestID string    `json:"request_id"`
			APIKeyID  int64     `json:"api_key_id"`
			CreatedAt time.Time `json:"created_at"`
		}
		if err := json.Unmarshal(evidence.Log, &log); err != nil {
			return "", fmt.Errorf("decision %d: invalid source log: %w", i+1, err)
		}
		if log.RequestID != d.RequestID || log.APIKeyID != d.APIKeyID || log.CreatedAt.Before(day) || !log.CreatedAt.Before(end) {
			return "", fmt.Errorf("decision %d: source log key or timestamp mismatch", i+1)
		}
		additions = append(additions, evidence.Log)
	}
	payload, err := json.Marshal(additions)
	return string(payload), err
}

func (r *UsageDayReport) preview(ctx context.Context, tx *sql.Tx, day, end time.Time, plan *UsageDayPlan, additions string) error {
	if r.Generation != plan.Generation {
		return errors.New("day generation changed since audit")
	}
	if !r.Plan.matches(plan.Decisions) {
		return errors.New("decisions must cover the exact audited differences")
	}
	// Compare the source JSON with its PostgreSQL representation to detect
	// truncation, rounding and missing columns. A recorded NULL is explicit.
	var invalid bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS (
  SELECT FROM jsonb_array_elements($1::jsonb) item
   CROSS JOIN LATERAL jsonb_populate_record(NULL::usage_logs,item) l
   WHERE to_jsonb(l)-'id'-'created_at' <> item-'created_at'
    OR EXISTS (SELECT FROM pg_attribute WHERE attrelid='usage_logs'::regclass AND attnum>0 AND attnotnull
               AND attname <> 'id' AND item->>attname IS NULL)
    OR NOT EXISTS (SELECT FROM api_keys k WHERE k.id=l.api_key_id AND k.user_id=l.user_id)
    OR l.created_at < $2 OR l.created_at >= $3 OR btrim(l.model)=''
    OR LEAST(l.input_tokens,l.output_tokens,l.cache_creation_tokens,l.cache_read_tokens,
       l.cache_creation_5m_tokens,l.cache_creation_1h_tokens,l.cache_creation_30m_tokens,l.cache_creation_12h_tokens,
       l.image_input_tokens,l.image_output_tokens,l.image_input_cost,l.image_output_cost,l.image_count,l.video_count,
       l.input_cost,l.output_cost,l.cache_creation_cost,l.cache_read_cost,l.total_cost,l.actual_cost,
       l.rate_multiplier,l.account_rate_multiplier,l.account_stats_cost) < 0
 )`, additions, day, end).Scan(&invalid); err != nil {
		return err
	}
	if invalid {
		return errors.New("invalid or incomplete source log")
	}
	r.Projected = &UsageDayTotals{}
	if err := r.Projected.read(ctx, tx, day, end, additions); err != nil {
		return err
	}
	r.ProjectedDifferences = &UsageDayDifferences{}
	if err := r.ProjectedDifferences.read(ctx, tx, day, end, additions); err != nil {
		return err
	}
	r.Plan = plan
	return r.fingerprint()
}

func (r *UsageDayReport) fingerprint() error {
	raw, err := json.Marshal(r)
	if err != nil {
		return err
	}
	r.Fingerprint = fmt.Sprintf("%x", sha256.Sum256(raw))
	return nil
}

func (p *UsageDayPlan) matches(decisions []UsageDayDecision) bool {
	type key struct {
		request string
		apiKey  int64
	}
	unmatched := make(map[key]UsageDayDecision, len(p.Decisions))
	for _, d := range p.Decisions {
		unmatched[key{d.RequestID, d.APIKeyID}] = d
	}
	if len(unmatched) != len(p.Decisions) {
		return false
	}
	for _, d := range decisions {
		k := key{d.RequestID, d.APIKeyID}
		original, ok := unmatched[k]
		if !ok || !d.CreatedAt.Equal(original.CreatedAt) {
			return false
		}
		d.CreatedAt = original.CreatedAt
		d.Resolution, d.EvidencePath, d.EvidenceSHA256 = "unresolved", "", ""
		if d != original {
			return false
		}
		delete(unmatched, k)
	}
	return len(unmatched) == 0
}
