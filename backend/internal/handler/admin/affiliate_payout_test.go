//go:build unit

package admin

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type payoutHTTPRepo struct {
	service.AffiliateRepository
	actor, owner, id    int64
	operation, decision string
}

func (r *payoutHTTPRepo) ListAffiliatePayouts(_ context.Context, userID int64) ([]service.AffiliatePayout, error) {
	r.owner = userID
	return []service.AffiliatePayout{}, nil
}
func (r *payoutHTTPRepo) ReserveAffiliatePayout(_ context.Context, userID, actorID int64, amount float64, operationID string) (*service.AffiliatePayout, error) {
	r.actor, r.owner, r.operation = actorID, userID, operationID
	return &service.AffiliatePayout{UserID: userID, Amount: amount, CreatedBy: actorID, Replayed: true}, nil
}
func (r *payoutHTTPRepo) DecideAffiliatePayout(_ context.Context, userID, id, actorID int64, decision string) (*service.AffiliatePayout, error) {
	r.actor, r.id, r.owner, r.decision = actorID, id, userID, decision
	return nil, service.ErrAffiliatePayoutBlocked
}

func TestAffiliatePayoutHTTP(t *testing.T) {
	repo := &payoutHTTPRepo{}
	h := NewAffiliateHandler(service.NewAffiliateService(repo, nil, nil, nil), nil)
	r := gin.New()
	r.Use(func(c *gin.Context) {
		if c.GetHeader("Authorization") != "" {
			c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 10})
		}
		c.Next()
	})
	r.GET("/payouts", h.ListAffiliatePayouts)
	r.POST("/payouts", h.ReserveAffiliatePayout)
	r.POST("/payouts/:id/decision", h.DecideAffiliatePayout)
	send := func(method, path, body, key, auth string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Authorization", auth)
		req.Header.Set("Idempotency-Key", key)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		return w
	}
	const valid = `{"user_id":7,"amount":2.12000001,"created_by":99}`
	require.Equal(t, 401, send(http.MethodPost, "/payouts", valid, "example", "").Code)
	require.Equal(t, 400, send(http.MethodPost, "/payouts", valid, "", "admin").Code)
	require.Equal(t, 400, send(http.MethodPost, "/payouts", `{"user_id":7,"amount":0.000000001}`, "example", "admin").Code)
	require.Equal(t, 400, send(http.MethodPost, "/payouts/2/decision", `{"user_id":7}`, "", "admin").Code)
	require.Equal(t, 400, send(http.MethodGet, "/payouts", "", "", "admin").Code)
	require.Zero(t, repo.actor)
	require.Zero(t, repo.owner)
	w := send(http.MethodPost, "/payouts", valid, "example", "admin")
	require.Equal(t, 200, w.Code)
	require.Equal(t, "true", w.Header().Get("X-Idempotency-Replayed"))
	require.Equal(t, int64(10), repo.actor)
	require.Equal(t, int64(7), repo.owner)
	require.Len(t, repo.operation, 64)
	w = send(http.MethodPost, "/payouts/2/decision", `{"user_id":7,"decision":"paid","decided_by":99}`, "", "admin")
	require.Equal(t, 409, w.Code)
	require.Contains(t, w.Body.String(), "AFFILIATE_PAYOUT_BLOCKED")
	require.Equal(t, "paid", repo.decision)
	require.Equal(t, int64(10), repo.actor)
	require.Equal(t, int64(2), repo.id)
	w = send(http.MethodGet, "/payouts?user_id=12", "", "", "admin")
	require.Equal(t, 200, w.Code)
	require.Equal(t, int64(12), repo.owner)
}
