package repository

import (
	"context"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

func (r *affiliateRepository) ListAffiliateSources(ctx context.Context, page, pageSize int) ([]service.AffiliateSourceEvent, int64, error) {
	client := clientFromContext(ctx, r.client)
	// Historical payment audit entries may contain plain text. Restrict the
	// scan to manually marked rebate events and decode just the current page
	// in Go rather than casting the whole audit table to JSON on each request.
	const filter = ` FROM payment_audit_logs WHERE action='AFFILIATE_REBATE_QUEUED' AND detail ~ $1`
	const marker = `"reconciliation_reason"[[:space:]]*:[[:space:]]*"(` + service.AffiliateSourceHistoricalSettingsChanged + `|` + service.AffiliateSourceHistoricalTermsChanged + `)"`
	total, err := queryAffiliateRecordCount(ctx, client, "SELECT COUNT(*)"+filter, marker)
	if err != nil {
		return nil, 0, err
	}
	rows, err := client.QueryContext(ctx, "SELECT id,order_id,detail,created_at"+filter+" ORDER BY id DESC LIMIT $2 OFFSET $3", marker, pageSize, (page-1)*pageSize)
	if err != nil {
		return nil, 0, err
	}
	defer func() { _ = rows.Close() }()
	items := make([]service.AffiliateSourceEvent, 0, pageSize)
	for rows.Next() {
		var id int64
		var key, detail string
		var created time.Time
		if err := rows.Scan(&id, &key, &detail, &created); err != nil {
			return nil, 0, err
		}
		items = append(items, service.NewAffiliateSourceEvent(id, key, detail, created))
	}
	return items, total, rows.Err()
}
