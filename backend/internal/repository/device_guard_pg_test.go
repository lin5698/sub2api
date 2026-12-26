//go:build unit

package repository

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	dbent "github.com/Wei-Shaw/sub2api/ent"
	_ "github.com/Wei-Shaw/sub2api/ent/runtime"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

// This test exercises the real creation transaction and the production SQL migrations.
// Use only a disposable local PostgreSQL instance; the test creates its own database.
func TestDeviceGuardPostgres(t *testing.T) {
	dsn := os.Getenv("GUARD_TEST_PG_DSN")
	if dsn == "" {
		t.Skip("set GUARD_TEST_PG_DSN to a disposable local PostgreSQL instance")
	}
	require.True(t, strings.HasPrefix(dsn, "host=/") || strings.HasPrefix(dsn, "host=127.0.0.1 "))
	admin, err := sql.Open("postgres", dsn)
	require.NoError(t, err)
	defer admin.Close()
	name := fmt.Sprintf("guard_device_%d", time.Now().UnixNano())
	_, err = admin.Exec("CREATE DATABASE " + name)
	require.NoError(t, err)
	defer func() { _, err := admin.Exec("DROP DATABASE " + name); require.NoError(t, err) }()
	db, err := sql.Open("postgres", dsn+" dbname="+name)
	require.NoError(t, err)
	defer db.Close()
	ctx := context.Background()
	require.NoError(t, ApplyMigrations(ctx, db))
	client := dbent.NewClient(dbent.Driver(entsql.OpenDB(dialect.Postgres, db)))
	repo := newUserRepositoryWithSQL(client, db)
	auth := service.NewAuthService(client, repo, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	one := 1
	policy := service.GuardPolicy{Mode: "enforce", RegisterLimit: &one, LoginLimit: &one, WindowDays: 30, RegisterAction: "review"}
	request := func(device, flow string) context.Context {
		return service.WithDeviceGuardVerified(service.WithGuardContext(ctx, &service.GuardContext{Policy: policy, DeviceHash: device, FlowHash: flow}))
	}
	account := func(name string) *service.User {
		return &service.User{Email: name + "@example.test", PasswordHash: "hash", Role: service.RoleUser, Status: service.StatusActive, Concurrency: 1}
	}
	var wg sync.WaitGroup
	users := []*service.User{account("first"), account("second")}
	outcomes := make([]error, len(users))
	for i, u := range users {
		wg.Add(1)
		go func() { defer wg.Done(); outcomes[i] = repo.CreateWithEmailAliasGuard(request("shared", "flow"), u) }()
	}
	wg.Wait()
	if outcomes[0] != nil {
		users[0], users[1] = users[1], users[0]
		outcomes[0], outcomes[1] = outcomes[1], outcomes[0]
	}
	require.NoError(t, outcomes[0])
	require.Equal(t, "DEVICE_REVIEW_PENDING", infraerrors.Reason(outcomes[1]))
	require.Regexp(t, "^[0-9a-f]{64}$", infraerrors.FromError(outcomes[1]).Metadata["review_ref"])
	var n int
	require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM users").Scan(&n))
	require.Equal(t, 1, n)
	require.NoError(t, auth.GuardDeviceLogin(request("shared", "flow"), users[0]), "repeat login does not need another slot")
	review, err := auth.CurrentDeviceGuardReview(request("shared", "flow"), "")
	require.NoError(t, err)
	require.NotNil(t, review)
	require.Equal(t, "pending", review.Status)
	require.Equal(t, "register_limit", review.Reason)
	require.Empty(t, review.ReviewNote)
	require.NoError(t, auth.ReviewDeviceGuard(ctx, review.ID, users[0].ID, true, "verified"))
	require.Error(t, auth.ReviewDeviceGuard(ctx, review.ID, users[0].ID, false, "late rejection"))
	require.Equal(t, "DEVICE_REVIEW_PENDING", infraerrors.Reason(repo.Create(request("shared", "anotherflow"), users[1])))
	// Approved identity is bound to the flow; a failed outer transaction restores the exemption.
	tx, err := client.Tx(ctx)
	require.NoError(t, err)
	defer func() { _ = tx.Rollback() }()
	require.NoError(t, repo.Create(dbent.NewTxContext(request("shared", "flow"), tx), users[1]))
	// Another application process does not share the in-memory key lock.
	// Its database connection must still be unable to acquire this device.
	var acquired bool
	require.NoError(t, db.QueryRow("SELECT pg_try_advisory_xact_lock($1)", advisoryLockHash("guard:device:shared")).Scan(&acquired))
	require.False(t, acquired)
	require.NoError(t, tx.Rollback())
	require.NoError(t, repo.Create(request("shared", "flow"), users[1]))
	review, err = auth.CurrentDeviceGuardReview(request("shared", "flow"), "")
	require.NoError(t, err)
	require.Equal(t, "used", review.Status)
	require.NoError(t, repo.Delete(service.WithDeviceGuardRollback(request("shared", "flow")), users[1].ID))
	require.NoError(t, db.QueryRow("SELECT count(*) FROM guard_device_accounts WHERE device_hash='shared'").Scan(&n))
	require.Equal(t, 1, n)
	review, err = auth.CurrentDeviceGuardReview(request("shared", "flow"), "")
	require.NoError(t, err)
	require.Equal(t, "approved", review.Status)
	require.NoError(t, auth.GuardDeviceLogin(request("other", "otherflow"), users[0]))
	require.Equal(t, "DEVICE_REVIEW_PENDING", infraerrors.Reason(repo.Create(request("other", "otherflow"), account("auto-login"))))
	review, err = auth.CurrentDeviceGuardReview(request("other", "otherflow"), "")
	require.NoError(t, err)
	require.Equal(t, "login_limit", review.Reason)
	require.NoError(t, auth.ReviewDeviceGuard(ctx, review.ID, users[0].ID, false, "not verified"))
	require.Equal(t, "DEVICE_REVIEW_REJECTED", infraerrors.Reason(repo.Create(request("other", "otherflow"), account("auto-login"))))
	require.NoError(t, db.QueryRow("SELECT count(*) FROM users WHERE deleted_at IS NULL").Scan(&n))
	require.Equal(t, 1, n)
	adminUser := &service.User{ID: 1000, Role: service.RoleAdmin, Status: service.StatusActive}
	require.NoError(t, auth.GuardDeviceLogin(request("shared", "rescue"), adminUser))
	require.NoError(t, db.QueryRow("SELECT count(*) FROM guard_device_accounts WHERE user_id=$1", adminUser.ID).Scan(&n))
	require.Zero(t, n)

	t.Run("login slots and review consumption are serialized", func(t *testing.T) {
		other := account("existing")
		require.NoError(t, repo.Create(ctx, other)) // admin-created users have no browser
		attempts := []*service.User{users[0], other}
		for i, u := range attempts {
			wg.Add(1)
			go func() { defer wg.Done(); outcomes[i] = auth.GuardDeviceLogin(request("race", "login"), u) }()
		}
		wg.Wait()
		if outcomes[0] != nil {
			attempts[0], attempts[1] = attempts[1], attempts[0]
			outcomes[0], outcomes[1] = outcomes[1], outcomes[0]
		}
		require.NoError(t, outcomes[0])
		require.ErrorIs(t, outcomes[1], service.ErrDeviceReviewPending)
		current := request("race", "login")
		require.ErrorIs(t, auth.GuardDeviceLogin(current, attempts[1]), service.ErrDeviceReviewPending)
		item, err := auth.CurrentDeviceGuardReview(current, "")
		require.NoError(t, err)
		require.Equal(t, "login", item.Action)
		require.Equal(t, "login_limit", item.Reason)
		require.Empty(t, item.MaskedEmail)
		require.Nil(t, item.UserID)
		items, total, err := auth.ListDeviceGuardReviews(ctx, "pending", 1, 100)
		require.NoError(t, err)
		require.Len(t, items, int(total))
		require.Equal(t, item.ID, items[0].ID)
		require.Equal(t, attempts[1].ID, *items[0].UserID)
		require.Equal(t, 1, items[0].LoginCount)
		require.NotEqual(t, attempts[1].Email, items[0].MaskedEmail)
		require.NoError(t, db.QueryRow("SELECT count(*) FROM guard_device_reviews WHERE device_hash='race'").Scan(&n))
		require.Equal(t, 1, n)
		require.Error(t, auth.ReviewDeviceGuard(ctx, item.ID, 1, true, "   "))
		for i := range outcomes {
			wg.Add(1)
			go func() {
				defer wg.Done()
				outcomes[i] = auth.ReviewDeviceGuard(ctx, item.ID, int64(i+1), true, "verified")
			}()
		}
		wg.Wait()
		if outcomes[0] != nil {
			outcomes[0], outcomes[1] = outcomes[1], outcomes[0]
		}
		require.NoError(t, outcomes[0])
		require.ErrorIs(t, outcomes[1], service.ErrDeviceReviewConflict)
		require.NoError(t, auth.GuardDeviceLogin(current, attempts[1]))
		require.NoError(t, auth.GuardDeviceLogin(current, attempts[1]))
		item, err = auth.CurrentDeviceGuardReview(current, "")
		require.NoError(t, err)
		require.Equal(t, "used", item.Status)
		_, err = db.Exec("UPDATE guard_device_accounts SET last_login_at=now()-interval '31 days' WHERE device_hash='race' AND user_id=$1", attempts[1].ID)
		require.NoError(t, err)
		require.ErrorIs(t, auth.GuardDeviceLogin(current, attempts[1]), service.ErrDeviceReviewPending, "a consumed exception cannot be reused")
	})
	t.Run("two tabs share cookies but never review progress", func(t *testing.T) {
		current := request("shared", "tabs")
		apply := func(name string, expected error) string {
			t.Helper()
			err := repo.Create(current, account(name))
			require.ErrorIs(t, err, expected)
			ref := infraerrors.FromError(err).Metadata["review_ref"]
			require.Regexp(t, "^[0-9a-f]{64}$", ref)
			return ref
		}
		read := func(ref string) *service.DeviceGuardReview {
			t.Helper()
			review, err := auth.CurrentDeviceGuardReview(current, ref)
			require.NoError(t, err)
			return review
		}
		a := apply("tab-a", service.ErrDeviceReviewPending)
		b := apply("tab-b", service.ErrDeviceReviewPending)
		require.NotEqual(t, a, b)
		require.Equal(t, a, apply("tab-a", service.ErrDeviceReviewPending))
		require.NoError(t, auth.ReviewDeviceGuard(ctx, read(b).ID, 1, true, "confirmed B"))
		require.Equal(t, "pending", read(a).Status)
		require.Equal(t, "approved", read(b).Status)
		require.Equal(t, read(b).ID, read("").ID, "legacy clients can request the most recent review")
		for _, other := range []context.Context{request("different", "tabs"), request("shared", "other-flow")} {
			_, err := auth.CurrentDeviceGuardReview(other, b)
			require.ErrorIs(t, err, service.ErrDeviceReviewNotFound)
		}
		_, err := auth.CurrentDeviceGuardReview(current, strings.Repeat("0", 64))
		require.ErrorIs(t, err, service.ErrDeviceReviewNotFound)
		require.NoError(t, auth.ReviewDeviceGuard(ctx, read(a).ID, 1, false, "rejected A"))
		require.Equal(t, a, apply("tab-a", service.ErrDeviceReviewRejected))
		require.Equal(t, "rejected", read(a).Status)
		_, err = db.Exec("UPDATE guard_device_reviews SET expires_at=now()-interval '1 second' WHERE id=$1", read(a).ID)
		require.NoError(t, err)
		newRef := apply("tab-a", service.ErrDeviceReviewPending)
		require.NotEqual(t, a, newRef)
		require.Equal(t, "expired", read(a).Status)
		require.Equal(t, "pending", read(newRef).Status)
	})
	t.Run("external transaction rollback retains only the application", func(t *testing.T) {
		current := request("shared", "outside")
		tx, err := client.Tx(ctx)
		require.NoError(t, err)
		defer func() { _ = tx.Rollback() }()
		err = repo.Create(dbent.NewTxContext(current, tx), account("outside"))
		require.ErrorIs(t, err, service.ErrDeviceReviewPending)
		require.NoError(t, tx.Rollback())
		item, err := auth.CurrentDeviceGuardReview(current, "")
		require.NoError(t, err)
		require.Equal(t, "pending", item.Status)
		_, err = db.Exec("UPDATE guard_device_reviews SET expires_at=now()-interval '1 second' WHERE id=$1", item.ID)
		require.NoError(t, err)
		require.ErrorIs(t, auth.ReviewDeviceGuard(ctx, item.ID, 1, true, "late"), service.ErrDeviceReviewConflict)
		item, err = auth.CurrentDeviceGuardReview(current, "")
		require.NoError(t, err)
		require.Equal(t, "expired", item.Status)
		require.ErrorIs(t, repo.Create(current, account("outside")), service.ErrDeviceReviewPending)
		retry, err := auth.CurrentDeviceGuardReview(current, "")
		require.NoError(t, err)
		require.NotEqual(t, item.ID, retry.ID)
		require.NoError(t, auth.ReviewDeviceGuard(ctx, retry.ID, 1, true, "verified"))
		require.ErrorIs(t, repo.Create(current, account("different-target")), service.ErrDeviceReviewPending)
		_, err = db.Exec("UPDATE guard_device_reviews SET expires_at=now()-interval '1 second' WHERE id=$1", retry.ID)
		require.NoError(t, err)
		require.ErrorIs(t, repo.Create(current, account("outside")), service.ErrDeviceReviewPending)
	})
	t.Run("missing browser requires verified identity and matching flow", func(t *testing.T) {
		noDevice := service.WithGuardContext(ctx, &service.GuardContext{Policy: policy, FlowHash: "missing"})
		require.ErrorIs(t, repo.Create(service.WithDeviceGuardVerified(noDevice), account("missing")), service.ErrDeviceIdentityRequired)
		candidate := service.WithGuardContext(ctx, &service.GuardContext{Policy: policy, CandidateDeviceHash: "candidate", FlowHash: "missing"})
		require.ErrorIs(t, repo.Create(candidate, account("missing")), service.ErrDeviceIdentityRequired)
		_, err := auth.CurrentDeviceGuardReview(candidate, "")
		require.ErrorIs(t, err, service.ErrDeviceReviewNotFound)
		require.ErrorIs(t, repo.Create(service.WithDeviceGuardVerified(candidate), account("missing")), service.ErrDeviceReviewPending)
		confirmed := request("candidate", "missing")
		item, err := auth.CurrentDeviceGuardReview(confirmed, "")
		require.NoError(t, err)
		require.Equal(t, "missing_device", item.Reason)
		_, err = auth.CurrentDeviceGuardReview(request("other-device", "missing"), "")
		require.ErrorIs(t, err, service.ErrDeviceReviewNotFound)
		require.ErrorIs(t, repo.Create(confirmed, account("missing")), service.ErrDeviceReviewPending)
		require.NoError(t, auth.ReviewDeviceGuard(ctx, item.ID, 1, true, "confirmed"))
		u := account("missing")
		require.NoError(t, repo.Create(confirmed, u))
		require.NoError(t, auth.GuardDeviceLogin(confirmed, u))
		item, err = auth.CurrentDeviceGuardReview(confirmed, "")
		require.NoError(t, err)
		require.Equal(t, "used", item.Status)
		require.NoError(t, repo.Delete(ctx, u.ID))
		require.ErrorIs(t, repo.Create(confirmed, account("after-delete")), service.ErrDeviceReviewPending, "normal deletion does not free a registration slot")
	})
	t.Run("block and observe modes cannot turn an old grant into a bypass", func(t *testing.T) {
		current := request("shared", "flow")
		service.GuardFromContext(current).Policy.RegisterAction = "block"
		require.ErrorIs(t, repo.Create(current, account(strings.Split(users[1].Email, "@")[0])), service.ErrDeviceRegisterLimit)
		current = request("shared", "watch")
		service.GuardFromContext(current).Policy.Mode = "observe"
		require.NoError(t, repo.Create(current, account("watch")))
		items, total, err := auth.ListDeviceGuardReviews(ctx, "observed", 1, 10)
		require.NoError(t, err)
		require.EqualValues(t, 1, total)
		require.Equal(t, "register_limit", items[0].Reason)
		require.ErrorIs(t, auth.ReviewDeviceGuard(ctx, items[0].ID, 1, true, "denied"), service.ErrDeviceReviewConflict)
		_, err = auth.CurrentDeviceGuardReview(request("shared", "watch"), "")
		require.ErrorIs(t, err, service.ErrDeviceReviewNotFound)
	})
	t.Run("observation storage failures do not deny authentication", func(t *testing.T) {
		_, err := db.Exec("ALTER TABLE guard_device_accounts RENAME TO unavailable_guard_device_accounts")
		require.NoError(t, err)
		defer func() {
			_, err := db.Exec("ALTER TABLE unavailable_guard_device_accounts RENAME TO guard_device_accounts")
			require.NoError(t, err)
		}()
		watch := request("observer", "flow")
		service.GuardFromContext(watch).Policy.Mode = "observe"
		require.NoError(t, repo.Create(watch, account("watch-failure")))
		require.NoError(t, auth.GuardDeviceLogin(watch, users[0]))
		enforce := request("observer", "flow")
		require.ErrorIs(t, repo.Create(enforce, account("enforce-failure")), service.ErrDeviceReviewUnavailable)
		require.ErrorIs(t, auth.GuardDeviceLogin(enforce, users[0]), service.ErrDeviceReviewUnavailable)
		off := request("observer", "flow")
		service.GuardFromContext(off).Policy.Mode = "off"
		require.NoError(t, repo.Create(off, account("off")))
		require.NoError(t, auth.GuardDeviceLogin(off, users[0]))
	})
	t.Run("cleanup respects the maximum policy window", func(t *testing.T) {
		_, err := db.Exec(`INSERT INTO guard_device_accounts(device_hash,user_id,last_login_at)
			VALUES ('old',1,now()-interval '91 days'),('recent',1,now()-interval '89 days')`)
		require.NoError(t, err)
		_, err = db.Exec(`UPDATE guard_device_reviews SET expires_at=now()-interval '91 days' WHERE device_hash='other'`)
		require.NoError(t, err)
		newRepo := newUserRepositoryWithSQL(client, db)
		require.NoError(t, newRepo.GuardDeviceLogin(request("retention", "flow"), users[0]))
		require.NoError(t, db.QueryRow("SELECT count(*) FROM guard_device_accounts WHERE device_hash='old'").Scan(&n))
		require.Zero(t, n)
		require.NoError(t, db.QueryRow("SELECT count(*) FROM guard_device_accounts WHERE device_hash='recent'").Scan(&n))
		require.Equal(t, 1, n)
		require.NoError(t, db.QueryRow("SELECT count(*) FROM guard_device_reviews WHERE device_hash='other'").Scan(&n))
		require.Zero(t, n)
	})
}
