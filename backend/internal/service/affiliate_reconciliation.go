package service

import (
	"context"
	"encoding/json"
	"math"
	"time"
)

// AffiliateSourceEvent identifies a funding event awaiting reconciliation.
// This is an audit event ID, never a ledger ID or a commission estimate.
type AffiliateSourceEvent struct {
	ID         int64      `json:"id"`
	SourceKind string     `json:"source_kind"`
	SourceID   int64      `json:"source_id,omitempty"`
	UserID     int64      `json:"user_id,omitempty"`
	OccurredAt *time.Time `json:"occurred_at,omitempty"`
	CreatedAt  time.Time  `json:"created_at"`
	Reason     string     `json:"reason"`
}

// Never return raw audit text, source keys, settings or speculative amounts.
func NewAffiliateSourceEvent(id int64, key, detail string, createdAt time.Time) AffiliateSourceEvent {
	item := AffiliateSourceEvent{ID: id, CreatedAt: createdAt, Reason: "invalid_source", SourceKind: "unknown"}
	kind, ref, err := parseAffiliateSourceKey(key)
	if err != nil {
		return item
	}
	var src struct {
		UserID     int64
		OccurredAt time.Time
		Reason     string `json:"reconciliation_reason"`
	}
	if json.Unmarshal([]byte(detail), &src) != nil || src.UserID <= 0 || src.OccurredAt.IsZero() {
		return item
	}
	switch src.Reason {
	case AffiliateSourceHistoricalSettingsChanged, AffiliateSourceHistoricalTermsChanged:
		item.SourceKind, item.SourceID = kind, ref
		item.UserID, item.OccurredAt, item.Reason = src.UserID, &src.OccurredAt, src.Reason
	}
	return item
}

func (s *AffiliateService) AdminListAffiliateSources(ctx context.Context, page, pageSize int) ([]AffiliateSourceEvent, int64, error) {
	if page < 1 || pageSize < 1 || pageSize > 100 || page > math.MaxInt/pageSize {
		return nil, 0, ErrAffiliateReviewInvalid
	}
	repo := s.guardRepository()
	if repo == nil {
		return nil, 0, ErrAffiliateReviewUnavailable
	}
	return repo.ListAffiliateSources(ctx, page, pageSize)
}
