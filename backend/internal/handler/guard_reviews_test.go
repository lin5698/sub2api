//go:build unit

package handler

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type deviceReviewStatusRepo struct {
	service.UserRepository
	result  *service.DeviceGuardReview
	err     error
	queried *service.GuardContext
	ref     string
}

func (s *deviceReviewStatusRepo) CurrentDeviceGuardReview(ctx context.Context, ref string) (*service.DeviceGuardReview, error) {
	s.queried = service.GuardFromContext(ctx)
	s.ref = ref
	return s.result, s.err
}

func (*deviceReviewStatusRepo) ListDeviceGuardReviews(context.Context, string, int, int) ([]service.DeviceGuardReview, int64, error) {
	panic("private status must not list other reviews")
}

func (*deviceReviewStatusRepo) ReviewDeviceGuard(context.Context, int64, int64, bool, string) error {
	panic("private status must not change other reviews")
}

func TestCurrentDeviceGuardReviewOnlyExposesStatusForCurrentFlow(t *testing.T) {
	gin.SetMode(gin.TestMode)
	actor, user := int64(8), int64(20)
	created := time.Date(2026, 1, 1, 3, 0, 0, 0, time.UTC)
	repo := &deviceReviewStatusRepo{result: &service.DeviceGuardReview{
		ID: 7, Action: "login", Reason: "shared_device", Status: "approved", UserID: &user,
		MaskedEmail: "x***@example.com", RegisteredCount: 4, LoginCount: 5,
		CreatedAt: created, ExpiresAt: created.Add(time.Hour), ReviewedBy: &actor, ReviewNote: "internal",
	}}
	h := AuthHandler{authService: service.NewAuthService(nil, repo, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)}
	query := func(ctx context.Context, args ...string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		url := "/status?user_id=42&review_id=21"
		for _, arg := range args {
			url += "&review_ref=" + arg
		}
		c.Request = httptest.NewRequestWithContext(ctx, "GET", url, nil)
		h.CurrentDeviceGuardReview(c)
		require.Equal(t, "no-store", w.Header().Get("Cache-Control"))
		return w
	}
	w := query(context.Background())
	require.Equal(t, http.StatusOK, w.Code)
	require.Nil(t, repo.queried)
	require.JSONEq(t, `{"code":0,"message":"success","data":null}`, w.Body.String())
	guard := &service.GuardContext{Policy: service.GuardPolicy{Mode: "enforce"}, FlowHash: "current", DeviceHash: "browser"}
	ctx := service.WithGuardContext(context.Background(), guard)
	w = query(ctx)
	require.Same(t, guard, repo.queried)
	require.Equal(t, http.StatusOK, w.Code)
	require.JSONEq(t, `{"code":0,"message":"success","data":{"operation":"login","status":"approved","created_at":"2026-01-01T03:00:00Z","expires_at":"2026-01-01T04:00:00Z"}}`, w.Body.String())
	ref := strings.Repeat("a", 64)
	w = query(ctx, ref)
	require.Equal(t, ref, repo.ref)
	require.NotContains(t, w.Body.String(), ref)
	for _, args := range [][]string{{""}, {"garbage"}, {"%zz"}, {ref, ref}} {
		w = query(ctx, args...)
		require.JSONEq(t, `{"code":0,"message":"success","data":null}`, w.Body.String())
	}
	repo.result = nil
	w = query(ctx)
	require.Equal(t, http.StatusOK, w.Code)
	require.JSONEq(t, `{"code":0,"message":"success","data":null}`, w.Body.String())
	repo.err = service.ErrDeviceReviewNotFound
	w = query(ctx)
	require.Equal(t, http.StatusOK, w.Code)
	require.JSONEq(t, `{"code":0,"message":"success","data":null}`, w.Body.String())
	repo.err = service.ErrDeviceReviewUnavailable
	w = query(ctx)
	require.Equal(t, http.StatusServiceUnavailable, w.Code)
	require.Contains(t, w.Body.String(), "DEVICE_REVIEW_UNAVAILABLE")
}
