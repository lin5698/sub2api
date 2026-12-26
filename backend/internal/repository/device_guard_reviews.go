package repository

import (
	"context"
	"database/sql"
	"errors"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

const deviceReviewStatusSQL = `CASE WHEN status IN ('pending','approved','rejected') AND expires_at <= statement_timestamp()
    THEN 'expired' ELSE status END`

// Reuse the flow-scoped target digest plus the row identity, so a new review
// after expiry gets a different opaque reference even for the same account.
// The reference is only a selector: device and flow are always checked too.
const deviceReviewRefSQL = `encode(sha256(convert_to('device-review/v1:' || id::text || ':' || target_hash, 'UTF8')), 'hex')`

func (r *userRepository) CurrentDeviceGuardReview(ctx context.Context, ref string) (*service.DeviceGuardReview, error) {
	g := service.GuardFromContext(ctx)
	if g == nil || g.Policy.Mode != "enforce" || g.FlowHash == "" {
		return nil, service.ErrDeviceReviewNotFound
	}
	device := g.DeviceHash
	if device == "" {
		device = g.CandidateDeviceHash
	}
	if device == "" {
		return nil, service.ErrDeviceReviewNotFound
	}
	var review service.DeviceGuardReview
	err := scanSingleRow(ctx, r.sql, `SELECT id,action,reason,`+deviceReviewStatusSQL+`,created_at,expires_at
        FROM guard_device_reviews WHERE device_hash=$1 AND flow_hash=$2 AND status<>'observed'
        AND ($3='' OR `+deviceReviewRefSQL+`=$3) ORDER BY id DESC LIMIT 1`,
		[]any{device, g.FlowHash, ref}, &review.ID, &review.Action, &review.Reason, &review.Status, &review.CreatedAt, &review.ExpiresAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, service.ErrDeviceReviewNotFound
	}
	if err != nil {
		return nil, deviceGuardError(err)
	}
	return &review, nil
}

func (r *userRepository) ListDeviceGuardReviews(ctx context.Context, status string, page, pageSize int) ([]service.DeviceGuardReview, int64, error) {
	const filter = ` FROM guard_device_reviews WHERE ($1='' OR (` + deviceReviewStatusSQL + `)=$1)`
	var total int64
	if err := scanSingleRow(ctx, r.sql, `SELECT count(*)`+filter, []any{status}, &total); err != nil {
		return nil, 0, deviceGuardError(err)
	}
	rows, err := r.sql.QueryContext(ctx, `SELECT id,action,reason,`+deviceReviewStatusSQL+`,user_id,masked_email,registered_count,
        login_count,created_at,expires_at,reviewed_at,reviewed_by,review_note`+filter+` ORDER BY id DESC LIMIT $2 OFFSET $3`, status, pageSize, (page-1)*pageSize)
	if err != nil {
		return nil, 0, deviceGuardError(err)
	}
	defer func() { _ = rows.Close() }() // rows.Err below reports iteration and close errors.
	items := make([]service.DeviceGuardReview, 0, pageSize)
	for rows.Next() {
		var item service.DeviceGuardReview
		if err := rows.Scan(&item.ID, &item.Action, &item.Reason, &item.Status, &item.UserID, &item.MaskedEmail, &item.RegisteredCount, &item.LoginCount,
			&item.CreatedAt, &item.ExpiresAt, &item.ReviewedAt, &item.ReviewedBy, &item.ReviewNote); err != nil {
			return nil, 0, deviceGuardError(err)
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, deviceGuardError(err)
	}
	return items, total, nil
}

func (r *userRepository) ReviewDeviceGuard(ctx context.Context, id, adminID int64, approve bool, note string) error {
	status := "rejected"
	if approve {
		status = "approved"
	}
	result, err := r.sql.ExecContext(ctx, `UPDATE guard_device_reviews SET status=$2,reviewed_by=$3,review_note=$4,
        reviewed_at=statement_timestamp(),expires_at=CASE WHEN $2='approved' THEN statement_timestamp()+interval '30 minutes' ELSE expires_at END
        WHERE id=$1 AND status='pending' AND expires_at>statement_timestamp()`, id, status, adminID, note)
	if err != nil {
		return deviceGuardError(err)
	}
	count, err := result.RowsAffected()
	if err != nil {
		return deviceGuardError(err)
	}
	if count != 1 {
		return service.ErrDeviceReviewConflict
	}
	return nil
}
