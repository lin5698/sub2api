//go:build unit

package routes

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/handler"
	adminhandler "github.com/Wei-Shaw/sub2api/internal/handler/admin"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type guardReviewRepo struct {
	service.AffiliateRepository
	service.AffiliateGuardRepository
	filter           service.AffiliateReviewFilter
	id, actor, owner int64
	approved         bool
	note             string
	decisionErr      error
}

func (s *guardReviewRepo) DecideAffiliateReview(_ context.Context, id, actor int64, approve bool, note string) (*service.AffiliateReview, error) {
	s.id, s.actor, s.approved, s.note = id, actor, approve, note
	if s.decisionErr != nil {
		return nil, s.decisionErr
	}
	return &service.AffiliateReview{ID: id, Status: service.AffiliateGuardRejected}, nil
}

func (s *guardReviewRepo) ListAffiliateReviews(_ context.Context, f service.AffiliateReviewFilter) ([]service.AffiliateReview, int64, error) {
	s.filter = f
	return []service.AffiliateReview{}, 0, nil
}

func (s *guardReviewRepo) ListAffiliateSources(_ context.Context, page, size int) ([]service.AffiliateSourceEvent, int64, error) {
	s.filter = service.AffiliateReviewFilter{Page: page, PageSize: size}
	return nil, 0, nil
}

func (s *guardReviewRepo) GetAffiliateReviewSummary(_ context.Context, id int64) (*service.AffiliateReviewSummary, error) {
	s.owner = id
	return &service.AffiliateReviewSummary{PendingAmount: 2.35, PendingCount: 1}, nil
}

func guardReviewRouter(t *testing.T, repo *guardReviewRepo) *gin.Engine {
	t.Helper()
	gin.SetMode(gin.TestMode)
	r := gin.New()
	settings := newScopedRouteSettings(t, nil)
	svc := service.NewAffiliateService(repo, nil, nil, nil)
	h := &handler.Handlers{Admin: &handler.AdminHandlers{Affiliate: adminhandler.NewAffiliateHandler(svc, nil)}, User: handler.NewUserHandler(nil, nil, nil, nil, svc, nil)}
	auth := func(c *gin.Context) {
		if c.GetHeader("Authorization") == "" {
			c.AbortWithStatus(http.StatusUnauthorized)
			return
		}
		c.Set("auth_method", service.AuditAuthMethodJWT)
		c.Set(string(middleware.ContextKeyUserRole), service.RoleAdmin)
		c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 9})
		c.Next()
	}
	audit := middleware.AuditLogMiddleware(func(c *gin.Context) { c.Next() })
	stepUp := middleware.StepUpAuthMiddleware(func(c *gin.Context) {
		if c.GetHeader("Authorization") != "verified" {
			c.AbortWithStatus(http.StatusForbidden)
			return
		}
		c.Next()
	})
	v1 := r.Group("/api/v1")
	RegisterAdminRoutes(v1, h, middleware.AdminAuthMiddleware(auth), audit, stepUp, settings, nil)
	RegisterUserRoutes(v1, h, middleware.JWTAuthMiddleware(auth), audit, nil, nil)
	return r
}

func guardRequest(router *gin.Engine, method, path, body, token string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, "/api/v1"+path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", token)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}

func TestGuardReviewRoutesAreAuthenticatedAndWritesRequireStepUp(t *testing.T) {
	r := guardReviewRouter(t, &guardReviewRepo{})
	for _, ep := range []struct{ method, path string }{
		{"GET", "/admin/guard/policy"}, {"PUT", "/admin/guard/policy"},
		{"GET", "/admin/guard/affiliate-reviews"}, {"POST", "/admin/guard/affiliate-reviews/9/decision"},
		{"GET", "/admin/guard/affiliate-sources"},
		{"GET", "/admin/guard/affiliate-payouts"}, {"POST", "/admin/guard/affiliate-payouts"},
		{"POST", "/admin/guard/affiliate-payouts/9/decision"},
		{"POST", "/admin/affiliates/users/9/withdraw"},
		{"GET", "/admin/guard/device-reviews"}, {"POST", "/admin/guard/device-reviews/8/decision"},
		{"GET", "/admin/local-captcha/records"}, {"POST", "/admin/local-captcha/records/request/decision"},
		{"GET", "/user/aff/review-summary"},
	} {
		t.Run(ep.method+ep.path, func(t *testing.T) {
			require.Equal(t, http.StatusUnauthorized, guardRequest(r, ep.method, ep.path, "", "").Code)
			if ep.method != "GET" {
				require.Equal(t, http.StatusForbidden, guardRequest(r, ep.method, ep.path, "{}", "unverified").Code)
			}
		})
	}
}

func TestGuardReviewRoutesRejectInvalidDecisionsAndUseAuthenticatedActor(t *testing.T) {
	repo := &guardReviewRepo{approved: true}
	r := guardReviewRouter(t, repo)
	for _, kind := range []string{"affiliate-reviews", "device-reviews"} {
		base := "/admin/guard/" + kind + "/"
		for _, bad := range []struct{ id, body string }{
			{"0", `{"approve":true,"reason":"ok"}`},
			{"8", `{"reason":"ok"}`},
			{"8", `{"approve":null,"reason":"ok"}`},
			{"8", `{"approve":false,"reason":"　 "}`},
			{"8", `{"approve":false,"reason":"ok\u0000"}`},
			{"8", `{"approve":true,"reason":"` + strings.Repeat("长", 501) + `"}`},
		} {
			rec := guardRequest(r, "POST", base+bad.id+"/decision", bad.body, "verified")
			require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
		}
	}
	require.Zero(t, repo.actor)
	rec := guardRequest(r, "POST", "/admin/guard/affiliate-reviews/8/decision", `{"approve":false,"reason":"  复核不符合条件  ","actor_id":99}`, "verified")
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.Equal(t, int64(9), repo.actor)
	require.Equal(t, int64(8), repo.id)
	require.False(t, repo.approved)
	require.Equal(t, "复核不符合条件", repo.note)
	repo.decisionErr = service.ErrAffiliateReviewConflict
	rec = guardRequest(r, "POST", "/admin/guard/affiliate-reviews/8/decision", `{"approve":true,"reason":"ok"}`, "verified")
	require.Equal(t, http.StatusConflict, rec.Code)
	require.Contains(t, rec.Body.String(), "AFFILIATE_REVIEW_CONFLICT")
}

func TestGuardReviewRoutesSeparateAdminFilteringFromPersonalSummary(t *testing.T) {
	repo := &guardReviewRepo{}
	r := guardReviewRouter(t, repo)
	for _, query := range []string{"inviter_id=0", "inviter_id=bad", "status=other"} {
		require.Equal(t, http.StatusBadRequest, guardRequest(r, "GET", "/admin/guard/affiliate-reviews?"+query, "", "verified").Code)
	}
	resp := guardRequest(r, "GET", "/admin/guard/affiliate-reviews?page=3&page_size=200&status=pending&inviter_id=42", "", "verified")
	require.Equal(t, "no-store", resp.Header().Get("Cache-Control"))
	require.Equal(t, http.StatusOK, resp.Code, resp.Body.String())
	require.Equal(t, service.AffiliateReviewFilter{Page: 3, PageSize: 100, Status: "pending", InviterID: 42}, repo.filter)
	require.JSONEq(t, `{"code":0,"message":"success","data":{"items":[],"total":0,"page":3,"page_size":100,"pages":1}}`, resp.Body.String())
	resp = guardRequest(r, "GET", "/user/aff/review-summary?inviter_id=42", "", "verified")
	require.Equal(t, http.StatusOK, resp.Code, resp.Body.String())
	require.Equal(t, "no-store", resp.Header().Get("Cache-Control"))
	require.Equal(t, int64(9), repo.owner)
	require.JSONEq(t, `{"code":0,"message":"success","data":{"pending_amount":2.35,"pending_count":1,"retry_amount":0,"retry_count":0}}`, resp.Body.String())
	resp = guardRequest(r, "GET", "/admin/guard/affiliate-sources?page=2&page_size=150", "", "verified")
	require.Equal(t, http.StatusOK, resp.Code, resp.Body.String())
	require.Equal(t, "no-store", resp.Header().Get("Cache-Control"))
	require.Equal(t, service.AffiliateReviewFilter{Page: 2, PageSize: 100}, repo.filter)
	require.JSONEq(t, `{"code":0,"message":"success","data":{"items":[],"total":0,"page":2,"page_size":100,"pages":1}}`, resp.Body.String())
	require.Equal(t, http.StatusNotFound, guardRequest(r, "GET", "/user/aff/affiliate-sources", "", "verified").Code)
	require.Equal(t, http.StatusNotFound, guardRequest(r, "POST", "/admin/guard/affiliate-sources/9/decision", "{}", "verified").Code)
}
