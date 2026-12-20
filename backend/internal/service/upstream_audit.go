package service

import (
	"context"
	"encoding/json"
	"math"
	"regexp"
	"time"
)

const UpstreamAuditPageSize = 12

// UpstreamAuditSample preserves database decimals and the historical rate, including unknown rates.
// Charged is a local usage estimate. Billing deduplication also covers key-only rate limits,
// so an old record cannot prove a wallet debit after a run-mode change.
type UpstreamAuditSample struct {
	RequestID *string   `json:"request_id"`
	IDStatus  string    `json:"id_status"`
	Model     string    `json:"model"`
	Group     string    `json:"group"`
	Base      string    `json:"base"`
	Rate      *string   `json:"rate"`
	SaleRate  string    `json:"sale_rate"`
	Charged   string    `json:"charged"`
	At        time.Time `json:"at"`
}

type UpstreamAuditAccount struct {
	ID            int64                 `json:"id"`
	Name          string                `json:"name"`
	Platform      string                `json:"platform"`
	Groups        []string              `json:"groups"`
	Rate          string                `json:"rate"`
	PurchasePrice *string               `json:"purchase_price"`
	SalePrice     *string               `json:"sale_price"`
	USDToCredits  *string               `json:"usd_to_credits"`
	Declared      *string               `json:"declared"`
	Samples       []UpstreamAuditSample `json:"samples"`
}

// Both views use the same wallet scope. Unlinked rows are counted separately in the overview.
const upstreamAuditWalletSQL = `billing_type = 0 AND subscription_id IS NULL AND billing_mode = 'token'
AND actual_cost > 0 AND actual_cost < 'Infinity'::numeric
AND COALESCE(image_count, 0) = 0 AND video_count = 0
AND image_input_tokens = 0 AND image_output_tokens = 0 AND image_input_cost = 0 AND image_output_cost = 0
AND COALESCE(NULLIF(image_size, ''), NULLIF(image_input_size, ''), NULLIF(image_output_size, ''),
             NULLIF(video_resolution, '')) IS NULL AND COALESCE(video_duration_seconds, 0) = 0
AND NULLIF(image_size_source, '') IS NULL AND COALESCE(image_size_breakdown, '{}'::jsonb) = '{}'::jsonb
AND pricing_snapshot->'media' IS NULL
AND request_type <> 5 AND COALESCE(request_id, '') !~ '^(grok_audio|grok_realtime|grok-video):'
AND COALESCE(inbound_endpoint, '') !~ '/(audio|images|videos|realtime)(/|$)'`

// A native CNY customer charge cannot stand in for a USD cost. Old rows without a
// snapshot used USD. A recorded zero base may mean the USD model price was missing.
const upstreamAuditBaseSQL = `CASE
  WHEN l.account_stats_cost > 0 AND l.account_stats_cost < 'Infinity'::numeric THEN l.account_stats_cost
  WHEN l.account_stats_cost IS NULL AND (l.pricing_snapshot IS NULL OR l.pricing_snapshot->>'currency' = 'USD')
       AND l.total_cost > 0 AND l.total_cost < 'Infinity'::numeric THEN l.total_cost
END`

// Count before paging. Only the page needs group names, probes and samples. Check IDs
// against all retained rows for the account, including rows outside the 50-sample window.
// request_type 5 is Live. Both hot and archived billing keys use (request_id, api_key_id).
const upstreamAuditSQL = `WITH matched AS (
  SELECT a.id, a.name
  FROM accounts a
  WHERE a.deleted_at IS NULL AND a.type = 'apikey'
    AND a.rate_multiplier >= 0 AND a.rate_multiplier < 'Infinity'::numeric
    AND ($1::text = '' OR strpos(lower(a.name), lower($1)) > 0 OR EXISTS (
      SELECT 1 FROM account_groups ag JOIN groups g ON g.id = ag.group_id
      WHERE ag.account_id = a.id AND g.deleted_at IS NULL AND strpos(lower(g.name), lower($1)) > 0
    ))
), page AS (
  SELECT id, name FROM matched ORDER BY name, id LIMIT $2 OFFSET $3
)
SELECT (SELECT count(*) FROM matched), COALESCE(json_agg(json_build_object(
  'id', a.id, 'name', a.name, 'platform', a.platform, 'rate', a.rate_multiplier::text,
  'probe', a.extra->'upstream_billing_probe',
  'purchase_price', NULLIF(buy.value, '')::numeric::text,
  'sale_price', NULLIF(sell.value, '')::numeric::text,
  'usd_to_credits', NULLIF(conversion.value, '')::numeric::text,
  'groups', COALESCE((
    SELECT json_agg(g.name ORDER BY g.name) FROM account_groups ag JOIN groups g ON g.id = ag.group_id
    WHERE ag.account_id = a.id AND g.deleted_at IS NULL
  ), '[]'),
  'samples', COALESCE((
    SELECT json_agg(json_build_object(
      'request_id', u.upstream_id,
      'id_status', CASE WHEN u.upstream_id IS NULL THEN 'missing'
        WHEN EXISTS (
          SELECT 1 FROM usage_logs dup WHERE dup.upstream_request_id = u.upstream_id
            AND dup.account_id = a.id AND dup.id <> u.id
        ) THEN 'duplicate' ELSE 'unique' END,
      'model', COALESCE(NULLIF(u.upstream_model, ''), u.model), 'group', COALESCE(g.name, ''),
      'base', COALESCE(u.base, 0)::text, 'rate', u.account_rate_multiplier::text,
      'sale_rate', u.rate_multiplier::text, 'charged', u.actual_cost::text, 'at', u.created_at
    ) ORDER BY u.created_at DESC, u.id DESC)
    FROM (
      SELECT id, CASE WHEN btrim(upstream_request_id) <> '' THEN upstream_request_id END AS upstream_id, upstream_model, model,
             COALESCE(served_group_id, group_id) AS served_id, ` + upstreamAuditBaseSQL + ` AS base,
             account_rate_multiplier, rate_multiplier, actual_cost, created_at
      FROM usage_logs l
      WHERE l.account_id = a.id AND ` + upstreamAuditWalletSQL + `
        AND (COALESCE(account_stats_cost, total_cost) >= 0 AND COALESCE(account_stats_cost, total_cost) < 'Infinity'::numeric)
        AND (account_rate_multiplier IS NULL OR (account_rate_multiplier >= 0 AND account_rate_multiplier < 'Infinity'::numeric))
        AND btrim(request_id) <> '' AND (
          EXISTS (SELECT 1 FROM usage_billing_dedup d WHERE d.request_id = l.request_id AND d.api_key_id = l.api_key_id)
          OR EXISTS (SELECT 1 FROM usage_billing_dedup_archive d WHERE d.request_id = l.request_id AND d.api_key_id = l.api_key_id)
        )
      ORDER BY created_at DESC, id DESC LIMIT 50
    ) u LEFT JOIN groups g ON g.id = u.served_id
  ), '[]')
) ORDER BY p.name, p.id), '[]')
FROM page p JOIN accounts a ON a.id = p.id
LEFT JOIN settings buy ON buy.key = 'upstream_audit_buy_' || a.id::text
LEFT JOIN settings conversion ON conversion.key = 'upstream_audit_usd_to_credits_' || a.id::text
LEFT JOIN settings sell ON sell.key = 'upstream_audit_sell'`

func (s *UsageService) UpstreamAudit(ctx context.Context, search string, page int, now time.Time) ([]UpstreamAuditAccount, int64, error) {
	page = min(max(page, 1), math.MaxInt/UpstreamAuditPageSize)
	rows, err := s.entClient.QueryContext(ctx, upstreamAuditSQL, search, UpstreamAuditPageSize, (page-1)*UpstreamAuditPageSize)
	if err != nil {
		return nil, 0, err
	}
	defer func() { _ = rows.Close() }()
	var total int64
	var payload []byte
	for rows.Next() {
		if err := rows.Scan(&total, &payload); err != nil {
			return nil, 0, err
		}
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	var pageRows []struct {
		UpstreamAuditAccount
		Probe json.RawMessage `json:"probe"`
	}
	if err := json.Unmarshal(payload, &pageRows); err != nil {
		return nil, 0, err
	}
	items := make([]UpstreamAuditAccount, len(pageRows))
	for i, row := range pageRows {
		items[i] = row.UpstreamAuditAccount
		items[i].Declared = upstreamAuditDeclared(row.Probe, now)
	}
	return items, total, nil
}

var upstreamAuditRatePattern = regexp.MustCompile(`^[0-9]{1,20}([.][0-9]{1,20})?$`)

// Preserve the base declaration from JSONB without a float64 round trip. A stale,
// unsuccessful or malformed probe only removes this account’s declaration.
func upstreamAuditDeclared(raw json.RawMessage, now time.Time) *string {
	var probe struct {
		Status     string    `json:"status"`
		FreshUntil time.Time `json:"fresh_until"`
		Data       struct {
			Rate json.Number `json:"resolved_rate_multiplier"`
		} `json:"data"`
	}
	if json.Unmarshal(raw, &probe) != nil || probe.Status != UpstreamBillingProbeStatusOK || !now.Before(probe.FreshUntil) {
		return nil
	}
	rate := probe.Data.Rate.String()
	if !upstreamAuditRatePattern.MatchString(rate) {
		return nil
	}
	return &rate
}

// Keep administrator-entered unit prices. Statement rows remain in the browser.
func (s *UsageService) SaveUpstreamAuditPrices(ctx context.Context, id int64, prices map[string]*string) error {
	data, err := json.Marshal(prices)
	if err != nil {
		return err
	}
	result, err := s.entClient.ExecContext(ctx, `INSERT INTO settings (key, value, updated_at)
SELECT CASE price.key
         WHEN 'purchase_price' THEN 'upstream_audit_buy_' || a.id::text
         WHEN 'usd_to_credits' THEN 'upstream_audit_usd_to_credits_' || a.id::text
         WHEN 'sale_price' THEN 'upstream_audit_sell'
       END,
       COALESCE(price.value,''), NOW()
FROM accounts a CROSS JOIN jsonb_each_text($2::jsonb) price
WHERE a.id=$1 AND a.type='apikey' AND a.deleted_at IS NULL
ON CONFLICT (key) DO UPDATE SET value=excluded.value, updated_at=excluded.updated_at`, id, string(data))
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrAccountNotFound
	}
	return nil
}
