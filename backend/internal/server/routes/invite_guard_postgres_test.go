//go:build unit

package routes

import (
	"context"
	"database/sql"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	dbent "github.com/Wei-Shaw/sub2api/ent"
	_ "github.com/Wei-Shaw/sub2api/ent/runtime"
	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/handler"
	"github.com/Wei-Shaw/sub2api/internal/repository"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/alicebob/miniredis/v2"
	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

// Exercise the real chain from a successful password login and a signed
// first-party browser cookie to the commission decision in the ledger.
func TestInviteGuardPostgres(t *testing.T) {
	dsn := os.Getenv("GUARD_TEST_PG_DSN")
	if dsn == "" {
		t.Skip("requires a disposable local PostgreSQL instance")
	}
	require.True(t, strings.HasPrefix(dsn, "host=/") || strings.HasPrefix(dsn, "host=127.0.0.1 "))
	pg, err := sql.Open("postgres", dsn)
	require.NoError(t, err)
	defer pg.Close()
	name := fmt.Sprintf("guard_routes_%d", time.Now().UnixNano())
	_, err = pg.Exec("CREATE DATABASE " + name)
	require.NoError(t, err)
	defer func() { _, err := pg.Exec("DROP DATABASE " + name); require.NoError(t, err) }()
	db, err := sql.Open("postgres", dsn+" dbname="+name)
	require.NoError(t, err)
	defer db.Close()
	ctx := context.Background()
	require.NoError(t, repository.ApplyMigrations(ctx, db))
	client := dbent.NewClient(dbent.Driver(entsql.OpenDB(dialect.Postgres, db)))
	cfg := &config.Config{}
	cfg.JWT.Secret = "guard-local-fixture-only"
	cfg.JWT.ExpireHour = 1
	cfg.JWT.RefreshTokenExpireDays = 1
	settings := service.NewSettingService(repository.NewSettingRepository(client), cfg)
	policy := service.DefaultGuardPolicy()
	policy.Mode = "enforce"
	policy.ReviewFirst = false
	require.NoError(t, settings.SetGuardPolicy(ctx, policy))
	users := repository.NewUserRepository(client, db)
	ledger := service.NewAffiliateService(repository.NewAffiliateRepository(client, db), settings, nil, nil)
	cache := redis.NewClient(&redis.Options{Addr: miniredis.RunT(t).Addr()})
	defer cache.Close()
	auth := service.NewAuthService(client, users, nil, repository.NewRefreshTokenCache(cache), cfg, settings, nil, nil, nil, nil, nil, ledger, nil)
	h := handler.NewAuthHandler(cfg, auth, nil, settings, nil, nil, nil, nil)
	router := gin.New()
	pass := func(c *gin.Context) { c.Next() }
	RegisterAuthRoutes(router.Group("/api/v1"), &handler.Handlers{Auth: h, Setting: &handler.SettingHandler{}}, pass, pass, cache, settings, nil)
	request := func(addr, path, body string, cookies []*http.Cookie) *httptest.ResponseRecorder {
		method := http.MethodPost
		if body == "" {
			method = http.MethodGet
		}
		req := httptest.NewRequest(method, "https://example.test/api/v1/auth/"+path, strings.NewReader(body))
		req.RemoteAddr = addr
		req.Header.Set("Content-Type", "application/json")
		for _, c := range cookies {
			req.AddCookie(c)
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}
	sqlExec := func(stmt string, args ...any) {
		t.Helper()
		_, err := db.ExecContext(ctx, stmt, args...)
		require.NoError(t, err)
	}
	create := func(n int, owner any) *service.User {
		t.Helper()
		u := &service.User{Email: fmt.Sprintf("test%d@example.test", n), Role: service.RoleUser, Status: service.StatusActive, Concurrency: 1}
		require.NoError(t, u.SetPassword("local-test-password"))
		require.NoError(t, users.Create(ctx, u))
		sqlExec("INSERT INTO user_affiliates(user_id,aff_code,inviter_id) VALUES ($1,$2,$3)", u.ID, fmt.Sprint(n), owner)
		return u
	}
	inviter := create(1, nil)
	friend := create(2, inviter.ID)
	independent := create(3, inviter.ID)
	login := func(ip string, u *service.User, cookies []*http.Cookie) *httptest.ResponseRecorder {
		return request(ip, "login", fmt.Sprintf(`{"email":%q,"password":"local-test-password"}`, u.Email), cookies)
	}
	ip1, ip2 := "192.0.2.1:1234", "198.51.100.10:2345"
	first := request(ip1, "device-context", "", nil)
	require.Equal(t, 200, first.Code)
	cookies := first.Result().Cookies()
	require.Len(t, cookies, 2)
	require.Equal(t, 200, login(ip1, inviter, cookies).Code)
	require.Equal(t, 200, login(ip2, friend, cookies).Code)
	own := request(ip1, "device-context", "", nil).Result().Cookies()
	require.Equal(t, 200, login(ip1, independent, own).Code)
	payment := func(u *service.User) *service.AffiliateGuardResult {
		t.Helper()
		var order int64
		require.NoError(t, db.QueryRow("INSERT INTO payment_orders(user_id, amount, pay_amount, status, expires_at) VALUES ($1,100,100,'COMPLETED',now()) RETURNING id", u.ID).Scan(&order))
		result, err := ledger.AccrueGuardedQuota(ctx, service.AffiliateGuardAccrual{InviterID: inviter.ID, InviteeID: u.ID, SourceOrderID: &order, Amount: 10})
		require.NoError(t, err)
		return result
	}
	require.Equal(t, "pending", payment(friend).Status)
	require.Equal(t, "released", payment(independent).Status, "same IP alone must not hold rewards")
	list, total, err := ledger.AdminListAffiliateReviews(ctx, service.AffiliateReviewFilter{Status: "pending"})
	require.NoError(t, err)
	require.EqualValues(t, 1, total)
	require.Equal(t, "shared_device", list[0].Reason)
	require.NotNil(t, list[0].Evidence)
	require.NotNil(t, list[0].Evidence.InviterLoginAt)
	require.NotNil(t, list[0].Evidence.InviteeLoginAt)
	released, _, err := ledger.AdminListAffiliateReviews(ctx, service.AffiliateReviewFilter{Status: "released"})
	require.NoError(t, err)
	require.Len(t, released, 1)
	require.Nil(t, released[0].Evidence, "a shared IP alone produces no evidence snapshot")
	one := 1
	policy.LoginLimit = &one
	require.NoError(t, settings.SetGuardPolicy(ctx, policy))
	denied := login(ip2, independent, cookies)
	require.Equal(t, 403, denied.Code)
	require.Contains(t, denied.Body.String(), "DEVICE_REVIEW_PENDING")
	require.NotContains(t, denied.Body.String(), "access_token")
	require.Equal(t, 200, login(ip2, friend, cookies).Code)
	progress := request(ip2, "device-review", "", cookies)
	require.Equal(t, 200, progress.Code)
	require.Contains(t, progress.Body.String(), "pending")
	require.NotContains(t, progress.Body.String(), "email")
	require.NotContains(t, request(ip2, "device-review", "", own).Body.String(), "pending")
	// A cluster needs two *different* recently refunded peers of the same
	// inviter and the same browser. Neither a request nor two refunds by one
	// person nor an unrelated invitee sharing that browser count as two.
	peerA := create(4, inviter.ID)
	peerB := create(5, inviter.ID)
	other := create(6, friend.ID)
	for _, u := range []*service.User{independent, peerA, peerB, other} {
		sqlExec("INSERT INTO guard_device_accounts(device_hash,user_id,last_login_at) VALUES ('cluster',$1,now())", u.ID)
	}
	refund := func(u *service.User, status string) {
		sqlExec("INSERT INTO payment_orders(user_id,amount,pay_amount,status,expires_at,refund_amount,refund_at) VALUES ($1,100,100,$2,now(),10,now())", u.ID, status)
	}
	signals := func(want ...string) {
		t.Helper()
		got, err := service.AffiliateGuardSignals(ctx, client, policy, inviter.ID, independent.ID, &service.AffiliateReviewEvidence{EvaluatedAt: time.Now()})
		require.NoError(t, err)
		require.Equal(t, want, got)
	}
	refund(peerA, "REFUNDED")
	refund(peerA, "PARTIALLY_REFUNDED")
	refund(other, "REFUNDED")
	refund(peerB, "REFUND_REQUESTED")
	signals()
	refund(peerB, "PARTIALLY_REFUNDED")
	signals("refund_cluster")
	require.Equal(t, "pending", payment(independent).Status)
	policy.ReviewRefundCluster = false
	signals()
	policy.ReviewRefundCluster = true
	sqlExec("UPDATE payment_orders SET refund_at=now()-interval '25 hours' WHERE user_id=$1", peerB.ID)
	signals()
	refund(peerB, "REFUNDED")
	sqlExec("UPDATE guard_device_accounts SET last_login_at=now()-interval '31 days' WHERE user_id=$1", peerB.ID)
	signals()
	policy.WindowDays = 40
	signals("refund_cluster")

	t.Run("OAuth review persists alone and the grant survives a failed binding", func(t *testing.T) {
		loginCtx := service.WithGuardContext(ctx, &service.GuardContext{Policy: policy, DeviceHash: "oauth-browser", FlowHash: "oauth-flow"})
		require.NoError(t, auth.GuardDeviceLogin(loginCtx, inviter))
		failBind := fmt.Errorf("intentional identity write failure")
		binds := 0
		login := func() (*service.TokenPair, error) {
			pair, _, err := auth.LoginOrRegisterOAuthWithBinding(loginCtx, independent.Email, "", "", "", "", "oidc", func(txCtx context.Context, id int64) error {
				binds++
				tx := dbent.TxFromContext(txCtx)
				require.NotNil(t, tx)
				_, err := tx.Client().AuthIdentity.Create().SetProviderType("oidc").SetProviderKey("test-issuer").SetProviderSubject("oauth-existing").SetUserID(id).Save(txCtx)
				if err != nil {
					return err
				}
				if binds == 1 {
					return failBind
				}
				return nil
			})
			return pair, err
		}
		check := func(status string, expected int) {
			t.Helper()
			item, err := auth.CurrentDeviceGuardReview(loginCtx, "")
			require.NoError(t, err)
			require.NotNil(t, item)
			require.Equal(t, status, item.Status)
			var slots, identities int
			require.NoError(t, db.QueryRow(`SELECT count(*) FROM guard_device_accounts WHERE device_hash='oauth-browser' AND user_id=$1`, independent.ID).Scan(&slots))
			require.NoError(t, db.QueryRow(`SELECT count(*) FROM auth_identities WHERE provider_subject='oauth-existing' AND user_id=$1`, independent.ID).Scan(&identities))
			require.Equal(t, expected, slots)
			require.Equal(t, expected, identities)
		}
		pair, err := login()
		require.ErrorIs(t, err, service.ErrDeviceReviewPending)
		require.Nil(t, pair)
		require.Zero(t, binds)
		check("pending", 0)
		item, err := auth.CurrentDeviceGuardReview(loginCtx, "")
		require.NoError(t, err)
		require.NoError(t, auth.ReviewDeviceGuard(ctx, item.ID, inviter.ID, true, "verified"))
		pair, err = login()
		require.ErrorIs(t, err, failBind)
		require.Nil(t, pair)
		check("approved", 0)
		pair, err = login()
		require.NoError(t, err)
		require.NotEmpty(t, pair.AccessToken)
		check("used", 1)
	})
}
