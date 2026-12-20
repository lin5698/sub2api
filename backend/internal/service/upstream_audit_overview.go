package service

import (
	"context"
	"encoding/json"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/timezone"
)

// UpstreamAuditOverview covers retained, linked wallet usage. Amounts use decimal
// strings. Missing estimates are null, including when no request can be priced.
type UpstreamAuditOverview struct {
	From                      *time.Time `json:"from"`
	Until                     time.Time  `json:"until"`
	AccountCount              int64      `json:"account_count"`
	Requests                  int64      `json:"requests"`
	ChargedCredits            string     `json:"charged_credits"`
	CostRequests              int64      `json:"cost_requests"`
	EstimatedCostUSD          *string    `json:"estimated_cost_usd"`
	PricedRequests            int64      `json:"priced_requests"`
	EstimatedRevenueCNY       *string    `json:"estimated_revenue_cny"`
	EstimatedCostCNY          *string    `json:"estimated_cost_cny"`
	EstimatedProfitCNY        *string    `json:"estimated_profit_cny"`
	EstimatedMarginPct        *string    `json:"estimated_margin_pct"`
	HasSalePrice              bool       `json:"has_sale_price"`
	MissingRateRequests       int64      `json:"missing_rate_requests"`
	MissingBaseRequests       int64      `json:"missing_base_requests"`
	MissingPurchaseRequests   int64      `json:"missing_purchase_requests"`
	MissingConversionRequests int64      `json:"missing_conversion_requests"`
	UnlinkedRequests          int64      `json:"unlinked_requests"`
	UnmatchedBillingKeys      int64      `json:"unmatched_billing_keys"`
	HistoryVerified           bool       `json:"history_verified"`
}

// Aggregate before joining prices. The historical account rate affects only
// supplier costs. Customer charges always come from actual_cost. Both directions
// of the billing-key check constrain only the originating side by time, since
// usage and billing can straddle midnight. All reads share one database snapshot.
const upstreamAuditOverviewSQL = `WITH account_usage AS (
  SELECT account_id, linked, rate IS NULL AS missing_rate,
         (rate IS NOT DISTINCT FROM 0) AS free,
         (base IS NULL AND rate IS DISTINCT FROM 0) AS missing_base,
         count(*) AS n, sum(actual_cost) AS charged,
         sum(CASE WHEN rate = 0 THEN 0 ELSE base * rate END) AS usd
  FROM (
    SELECT l.account_id, l.actual_cost,
           CASE WHEN l.account_rate_multiplier >= 0 AND l.account_rate_multiplier < 'Infinity'::numeric
                THEN l.account_rate_multiplier END AS rate,
           ` + upstreamAuditBaseSQL + ` AS base,
           (btrim(COALESCE(l.request_id, '')) <> '' AND
             (hot.request_id IS NOT NULL OR cold.request_id IS NOT NULL)) AS linked
    FROM usage_logs l
    JOIN accounts a ON a.id = l.account_id AND a.type = 'apikey'
    LEFT JOIN usage_billing_dedup hot USING (request_id, api_key_id)
    LEFT JOIN usage_billing_dedup_archive cold USING (request_id, api_key_id)
    WHERE l.created_at >= COALESCE($1::timestamptz, '-infinity'::timestamptz) AND l.created_at < $2
      AND ` + upstreamAuditWalletSQL + `
  ) detail
  GROUP BY account_id, linked, missing_rate, free, missing_base
), sale AS (
  SELECT (SELECT NULLIF(value, '')::numeric FROM settings WHERE key = 'upstream_audit_sell') AS price
), priced AS (
  SELECT u.*, sale.price AS sell, NULLIF(buy.value, '')::numeric AS buy,
         CASE WHEN free THEN 0 ELSE NULLIF(conversion.value, '')::numeric END AS conversion
  FROM account_usage u CROSS JOIN sale
  LEFT JOIN settings buy ON buy.key = 'upstream_audit_buy_' || u.account_id::text
  LEFT JOIN settings conversion ON conversion.key = 'upstream_audit_usd_to_credits_' || u.account_id::text
  WHERE linked
), totals AS (
  SELECT count(DISTINCT account_id) AS accounts, COALESCE(sum(n), 0) AS requests,
         COALESCE(sum(charged), 0) AS charged, sum(usd) AS usd,
         COALESCE(sum(n) FILTER (WHERE usd IS NOT NULL), 0) AS cost_requests,
         COALESCE(sum(n) FILTER (WHERE missing_rate), 0) AS missing_rate,
         COALESCE(sum(n) FILTER (WHERE missing_base), 0) AS missing_base,
         COALESCE(sum(n) FILTER (WHERE buy IS NULL), 0) AS missing_buy,
         COALESCE(sum(n) FILTER (WHERE conversion IS NULL), 0) AS missing_conversion,
         COALESCE(sum(n) FILTER (WHERE covered), 0) AS priced_requests,
         sum(charged * sell) FILTER (WHERE covered) * 0.0001 AS revenue,
         sum(usd * conversion * buy) FILTER (WHERE covered) * 0.0001 AS purchase
  FROM (
    SELECT *, usd IS NOT NULL AND buy IS NOT NULL AND sell IS NOT NULL AND conversion IS NOT NULL AS covered
    FROM priced
  ) prices
), unmatched AS (
  SELECT d.request_id, d.api_key_id FROM usage_billing_dedup d
  WHERE d.created_at >= COALESCE($1, '-infinity'::timestamptz) AND d.created_at < $2
    AND NOT EXISTS (SELECT 1 FROM usage_logs l WHERE l.request_id = d.request_id AND l.api_key_id = d.api_key_id)
  UNION
  SELECT d.request_id, d.api_key_id FROM usage_billing_dedup_archive d
  WHERE d.created_at >= COALESCE($1, '-infinity'::timestamptz) AND d.created_at < $2
    AND NOT EXISTS (SELECT 1 FROM usage_logs l WHERE l.request_id = d.request_id AND l.api_key_id = d.api_key_id)
)
SELECT json_build_object(
  'account_count', accounts, 'requests', requests, 'charged_credits', trim_scale(charged)::text,
  'cost_requests', cost_requests, 'estimated_cost_usd', trim_scale(usd)::text,
  'priced_requests', priced_requests, 'has_sale_price', sale.price IS NOT NULL,
  'estimated_revenue_cny', trim_scale(revenue)::text, 'estimated_cost_cny', trim_scale(purchase)::text,
  'estimated_profit_cny', trim_scale(revenue - purchase)::text,
  'estimated_margin_pct', trim_scale(round((revenue - purchase) * 100 / NULLIF(revenue, 0), 10))::text,
  'missing_rate_requests', missing_rate, 'missing_base_requests', missing_base,
  'missing_purchase_requests', missing_buy, 'missing_conversion_requests', missing_conversion,
  'unlinked_requests', (SELECT COALESCE(sum(n), 0) FROM account_usage WHERE NOT linked),
  'unmatched_billing_keys', (SELECT count(*) FROM unmatched),
  'history_verified', EXISTS (SELECT 1 FROM usage_stats_repair_control
     WHERE id = 1 AND timezone_name = $3 AND raw_safe_from <= COALESCE($1, timestamp '1970-01-01' AT TIME ZONE $3))
     AND NOT EXISTS (SELECT 1 FROM usage_stats_repair_days
       WHERE state = 'quarantine' AND day_start < $2 AND day_end > COALESCE($1, '-infinity'::timestamptz))
) FROM totals CROSS JOIN sale`

func (s *UsageService) UpstreamAuditOverview(ctx context.Context, from *time.Time, until time.Time) (*UpstreamAuditOverview, error) {
	rows, err := s.entClient.QueryContext(ctx, upstreamAuditOverviewSQL, from, until, timezone.Name())
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var payload []byte
	for rows.Next() {
		if err := rows.Scan(&payload); err != nil {
			return nil, err
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	overview := UpstreamAuditOverview{From: from, Until: until}
	if err := json.Unmarshal(payload, &overview); err != nil {
		return nil, err
	}
	return &overview, nil
}
