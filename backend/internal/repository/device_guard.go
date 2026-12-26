package repository

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"time"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	"github.com/Wei-Shaw/sub2api/internal/service"
)

// A registration reserves both the new account and its automatic first login.
// The caller must hold the same transaction-scoped device lock for both actions.
type deviceAttempt struct {
	guard                               *service.GuardContext
	action, device, target, maskedEmail string
	loginUserID                         *int64
	registered, loggedIn                int
	known                               bool
	grantID                             int64
}

func newDeviceAttempt(ctx context.Context, user *service.User, register bool) *deviceAttempt {
	g := service.GuardFromContext(ctx)
	if g == nil || g.Policy.Mode == "off" {
		return nil
	}
	d := &deviceAttempt{guard: g, device: g.DeviceHash, action: "register", maskedEmail: service.MaskEmail(user.Email)}
	if d.device == "" {
		d.device = g.CandidateDeviceHash
	}
	identity := normalizeEmailLookupValue(user.Email)
	if !register {
		d.action = "login"
		d.loginUserID = &user.ID
		identity = strconv.FormatInt(user.ID, 10)
	}
	// Scope the identity digest to an individual browser flow, so different
	// review attempts do not create a global index of registration addresses.
	d.target = fmt.Sprintf("%x", sha256.Sum256([]byte(g.FlowHash+":"+d.action+":"+identity)))
	return d
}

func (d *deviceAttempt) lockKey() string {
	if d.device == "" {
		return ""
	}
	return "guard:device:" + d.device
}

func (d *deviceAttempt) reason() string {
	p := d.guard.Policy
	register := d.action == "register"
	if d.guard.DeviceHash == "" && (p.LoginLimit != nil || (register && p.RegisterLimit != nil)) {
		return "missing_device"
	}
	if register && p.RegisterLimit != nil && d.registered >= *p.RegisterLimit {
		return "register_limit"
	}
	if !d.known && p.LoginLimit != nil && d.loggedIn >= *p.LoginLimit {
		return "login_limit"
	}
	return ""
}

func (d *deviceAttempt) check(ctx context.Context, q, queue sqlExecutor) error {
	p := d.guard.Policy
	if p.LoginLimit == nil && (d.action == "login" || p.RegisterLimit == nil) {
		return nil
	}
	if d.guard.DeviceHash != "" {
		err := scanSingleRow(ctx, q, `SELECT count(*) FILTER (WHERE registered_at >= statement_timestamp() - $2 * interval '24 hours'),
            count(*), COALESCE(bool_or(user_id=$3),false) FROM guard_device_accounts
            WHERE device_hash=$1 AND last_login_at >= statement_timestamp() - $2 * interval '24 hours'`,
			[]any{d.device, p.WindowDays, d.loginUserID}, &d.registered, &d.loggedIn, &d.known)
		if err != nil {
			return err
		}
	}
	reason := d.reason()
	if p.Mode == "enforce" && reason == "register_limit" && p.RegisterAction == "block" {
		return service.ErrDeviceRegisterLimit
	}
	if d.device == "" || d.guard.FlowHash == "" {
		if p.Mode == "observe" || reason == "" {
			return nil
		}
		return service.ErrDeviceIdentityRequired
	}
	if p.Mode == "observe" && reason == "" {
		return nil
	}
	if d.known {
		return nil
	}
	// A candidate cookie issued with the first response can be confirmed on a
	// retry. That alone must not let the same flow escape a missing-ID review.
	args := []any{d.device, d.guard.FlowHash, d.target, d.action, p.Mode == "observe"}
	var status, priorReason, ref string
	var id int64
	err := scanSingleRow(ctx, q, `SELECT id,status,reason,`+deviceReviewRefSQL+` FROM guard_device_reviews
        WHERE device_hash=$1 AND flow_hash=$2 AND target_hash=$3 AND action=$4
        AND ((status='observed')=$5) AND status <> 'used' AND expires_at>statement_timestamp()
        ORDER BY id DESC LIMIT 1`, args, &id, &status, &priorReason, &ref)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if reason == "" && priorReason != "missing_device" {
		return nil
	}
	if d.action == "register" && !service.DeviceGuardVerified(ctx) {
		if p.Mode == "observe" {
			return nil
		}
		return service.ErrDeviceIdentityRequired
	}
	switch status {
	case "observed":
		return nil
	case "approved":
		d.grantID = id
		return nil
	case "rejected":
		return service.ErrDeviceReviewRejected.WithMetadata(map[string]string{"review_ref": ref})
	case "pending":
		return service.ErrDeviceReviewPending.WithMetadata(map[string]string{"review_ref": ref})
	}
	status = "pending"
	if p.Mode == "observe" {
		status = "observed"
		queue = q
	}
	// With a caller-owned registration transaction this one insert must outlive
	// its rollback. Keep the wait bounded if the pool has no spare connection.
	writeCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	if queue == nil {
		return service.ErrDeviceReviewUnavailable
	}
	err = scanSingleRow(writeCtx, queue, `INSERT INTO guard_device_reviews
        (device_hash,flow_hash,target_hash,action,reason,status,user_id,masked_email,registered_count,login_count)
        VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10) RETURNING `+deviceReviewRefSQL,
		[]any{d.device, d.guard.FlowHash, d.target, d.action, reason, status, d.loginUserID, d.maskedEmail, d.registered, d.loggedIn}, &ref)
	if err != nil {
		return err
	}
	if status == "observed" {
		return nil
	}
	return service.ErrDeviceReviewPending.WithMetadata(map[string]string{"review_ref": ref})
}

func (d *deviceAttempt) record(ctx context.Context, q sqlExecutor, userID int64) error {
	if d.grantID != 0 {
		result, err := q.ExecContext(ctx, `UPDATE guard_device_reviews SET status='used',used_by_user_id=$2
            WHERE id=$1 AND status='approved' AND expires_at>statement_timestamp()`, d.grantID, userID)
		if err != nil {
			return err
		}
		count, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if count != 1 {
			return service.ErrDeviceReviewConflict
		}
	}
	if d.guard.DeviceHash != "" {
		_, err := q.ExecContext(ctx, `INSERT INTO guard_device_accounts(device_hash,user_id,registered_at,last_login_at)
            VALUES ($1,$2,CASE WHEN $3 THEN statement_timestamp() END,statement_timestamp())
            ON CONFLICT(device_hash,user_id) DO UPDATE SET last_login_at=EXCLUDED.last_login_at`,
			d.device, userID, d.action == "register")
		if err != nil {
			return err
		}
	}
	return nil
}

// Observation is optional. A failing statement must not poison the surrounding
// PostgreSQL registration transaction, including invitation-code redemption.
func (r *userRepository) recordDeviceRegistration(ctx context.Context, d *deviceAttempt, q sqlExecutor, userID int64) error {
	if d.guard.Policy.Mode == "observe" {
		if _, err := q.ExecContext(ctx, "SAVEPOINT device_observation"); err != nil {
			return err
		}
		err := d.check(ctx, q, q)
		if err == nil {
			err = d.record(ctx, q, userID)
		}
		if err != nil {
			if _, rollbackErr := q.ExecContext(ctx, "ROLLBACK TO SAVEPOINT device_observation"); rollbackErr != nil {
				return errors.Join(err, rollbackErr)
			}
			logger.LegacyPrintf("repository.device_guard", "registration observation unavailable: %v", err)
		}
		if _, err := q.ExecContext(ctx, "RELEASE SAVEPOINT device_observation"); err != nil {
			return err
		}
	} else if err := d.record(ctx, q, userID); err != nil {
		return err
	}
	if tx := dbent.TxFromContext(ctx); tx != nil {
		tx.OnCommit(func(next dbent.Committer) dbent.Committer {
			return dbent.CommitFunc(func(commitCtx context.Context, tx *dbent.Tx) error {
				if err := next.Commit(commitCtx, tx); err != nil {
					return err
				}
				d.guard.MarkDeviceRegistration(userID)
				r.cleanupDeviceGuard(commitCtx)
				return nil
			})
		})
	}
	return nil
}

func (r *userRepository) GuardDeviceLogin(ctx context.Context, user *service.User) error {
	d := newDeviceAttempt(ctx, user, false)
	if d == nil {
		return nil
	}
	// An existing-account OAuth login can also write an identity and grant
	// first-bind benefits. In that case the caller owns the transaction and
	// commits either a pending review alone or the complete login.
	tx := dbent.TxFromContext(ctx)
	owned := tx == nil
	if owned {
		var err error
		tx, err = r.client.Tx(ctx)
		if err != nil {
			return deviceGuardError(err)
		}
		defer func() { _ = tx.Rollback() }()
	}
	q := tx.Client()
	release, err := lockRepositoryScopedKeys(ctx, q, q, d.lockKey())
	if err != nil {
		return deviceGuardError(err)
	}
	defer release()
	decision := d.check(ctx, q, q)
	if decision == nil {
		if err := d.record(ctx, q, user.ID); err != nil {
			return deviceGuardError(err)
		}
	} else if !errors.Is(decision, service.ErrDeviceReviewPending) {
		return deviceGuardError(decision)
	}
	if !owned {
		tx.OnCommit(func(next dbent.Committer) dbent.Committer {
			return dbent.CommitFunc(func(commitCtx context.Context, tx *dbent.Tx) error {
				if err := next.Commit(commitCtx, tx); err != nil {
					return err
				}
				r.cleanupDeviceGuard(commitCtx)
				return nil
			})
		})
		return decision
	}
	if err := tx.Commit(); err != nil {
		return deviceGuardError(err)
	}
	r.cleanupDeviceGuard(ctx)
	return decision
}

// Opportunistic, bounded retention after commit. Never roll back a successful
// login or hold the account transaction open for maintenance. All policies have
// a maximum window of 90 days; active reviews are excluded independently.
func (r *userRepository) cleanupDeviceGuard(ctx context.Context) {
	now := time.Now().Unix()
	after := r.deviceCleanupAfter.Load()
	if now < after || !r.deviceCleanupAfter.CompareAndSwap(after, now+60) {
		return
	}
	cleanupCtx, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
	defer cancel()
	_, err := r.sql.ExecContext(cleanupCtx, `WITH old_accounts AS (
        SELECT device_hash,user_id FROM guard_device_accounts
        WHERE last_login_at < statement_timestamp() - interval '2160 hours'
        ORDER BY last_login_at LIMIT 500 FOR UPDATE SKIP LOCKED
    ), removed AS (
        DELETE FROM guard_device_accounts a USING old_accounts d
        WHERE a.device_hash=d.device_hash AND a.user_id=d.user_id
    ) DELETE FROM guard_device_reviews WHERE id IN (
        SELECT id FROM guard_device_reviews WHERE expires_at < statement_timestamp() - interval '2160 hours'
        ORDER BY expires_at LIMIT 500 FOR UPDATE SKIP LOCKED
    )`)
	if err != nil {
		logger.LegacyPrintf("repository.device_guard", "retention cleanup unavailable: %v", err)
	}
}

func deviceGuardError(err error) error {
	if service.IsDeviceGuardError(err) {
		return err
	}
	return service.ErrDeviceReviewUnavailable.WithCause(err)
}

func rollbackDeviceRegistration(ctx context.Context, q sqlExecutor, id int64) error {
	if !service.DeviceGuardRollback(ctx) {
		return nil
	}
	g := service.GuardFromContext(ctx)
	if g == nil || g.Policy.Mode == "off" {
		return nil
	}
	if _, err := q.ExecContext(ctx, `DELETE FROM guard_device_accounts WHERE user_id=$1 AND registered_at IS NOT NULL`, id); err != nil {
		return err
	}
	if _, err := q.ExecContext(ctx, `UPDATE guard_device_reviews SET status='approved',used_by_user_id=NULL
        WHERE action='register' AND used_by_user_id=$1 AND status='used' AND expires_at>statement_timestamp()`, id); err != nil {
		return err
	}
	g.MarkDeviceRegistration(0)
	return nil
}
