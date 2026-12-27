//go:build unit

package routes

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/handler"
	"github.com/Wei-Shaw/sub2api/internal/repository"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/alicebob/miniredis/v2"
	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

func TestLocalCaptchaRoutesKeepRawInputsOutOfGeneralAudit(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	h := &handler.Handlers{Auth: &handler.AuthHandler{}, Setting: &handler.SettingHandler{}}
	audit := middleware.AuditLogMiddleware(func(c *gin.Context) { c.AbortWithStatus(http.StatusTeapot) })
	RegisterAuthRoutes(r.Group("/api/v1"), h, func(c *gin.Context) { c.Next() }, audit, nil, nil, nil)
	for _, path := range []string{"challenge", "verify", "assistance", "assistance/status"} {
		t.Run(path, func(t *testing.T) {
			rec := guardRequest(r, http.MethodPost, "/auth/local-captcha/"+path, `{"target":"private@example.com",`, "")
			require.Equal(t, http.StatusBadRequest, rec.Code)
			require.Equal(t, "no-store", rec.Header().Get("Cache-Control"))
			require.NotContains(t, rec.Body.String(), "private@example.com")
		})
	}
	// Login and other existing auth actions must stay audited.
	require.Equal(t, http.StatusTeapot, guardRequest(r, http.MethodPost, "/auth/login", "{}", "").Code)
	for _, bad := range []string{"null", "{}{}", "[]", `{"browser":"browser-id"}`} {
		rec := guardRequest(r, http.MethodPost, "/auth/local-captcha/challenge", bad, "")
		require.Equal(t, http.StatusBadRequest, rec.Code)
		require.Empty(t, rec.Header().Values("Set-Cookie"))
	}
	oversize := guardRequest(r, http.MethodPost, "/auth/local-captcha/verify", "{}"+strings.Repeat(" ", 16<<10), "")
	require.Equal(t, http.StatusRequestEntityTooLarge, oversize.Code)
}

type captchaRouteSettings struct {
	service.SettingRepository
	disabled bool
}

func (*captchaRouteSettings) GetValue(context.Context, string) (string, error) {
	return "", service.ErrSettingNotFound
}

func (s *captchaRouteSettings) GetMultiple(context.Context, []string) (map[string]string, error) {
	if s.disabled {
		return map[string]string{}, nil
	}
	return map[string]string{service.SettingKeyLocalCaptchaEnabled: "true", service.SettingKeyLocalCaptchaMode: service.LocalCaptchaModeAlways}, nil
}

func newLocalCaptchaRouteFixture(t *testing.T) (*gin.Engine, *redis.Client, *miniredis.Miniredis) {
	t.Helper()
	return newCaptchaRoutesWithSettings(t, &captchaRouteSettings{})
}

func newCaptchaRoutesWithSettings(t *testing.T, provider *captchaRouteSettings) (*gin.Engine, *redis.Client, *miniredis.Miniredis) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	mr := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: mr.Addr(), MaxRetries: -1})
	t.Cleanup(func() { _ = client.Close() })
	cfg := &config.Config{}
	cfg.JWT.Secret = "local-captcha-http-test-only"
	settings := service.NewSettingService(provider, cfg)
	auth := service.NewAuthService(nil, nil, nil, nil, cfg, settings, nil, nil, nil, nil, nil, nil, nil)
	auth.SetLocalCaptchaStore(repository.NewLocalCaptchaStore(client))
	h := &handler.Handlers{Auth: handler.NewAuthHandler(cfg, auth, nil, settings, nil, nil, nil, nil), Admin: &handler.AdminHandlers{}, Setting: &handler.SettingHandler{}}
	r := gin.New()
	v1 := r.Group("/api/v1")
	next := func(c *gin.Context) { c.Next() }
	RegisterAuthRoutes(v1, h, next, next, client, nil, nil)
	admin := v1.Group("/admin", func(c *gin.Context) {
		c.Set("auth_method", c.GetHeader("Authorization"))
		c.Set(string(middleware.ContextKeyUserRole), service.RoleAdmin)
		c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 57})
		c.Next()
	})
	registerGuardReviewRoutes(admin, h, next)
	return r, client, mr
}

func captchaRoutePost(r *gin.Engine, remote string, cookie *http.Cookie, path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/"+path, strings.NewReader(body))
	req.RemoteAddr = remote
	req.Header.Set("Content-Type", "application/json")
	if cookie != nil {
		req.AddCookie(cookie)
	}
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	return rec
}

func TestLocalCaptchaNoBrowserCookieForUnavailableOrInvalidChallenge(t *testing.T) {
	provider := &captchaRouteSettings{disabled: true}
	r, _, mr := newCaptchaRoutesWithSettings(t, provider)
	for _, test := range []struct {
		disabled bool
		kind     string
		status   int
	}{{true, "slide", http.StatusServiceUnavailable}, {false, "unknown", http.StatusBadRequest}} {
		provider.disabled = test.disabled
		body := fmt.Sprintf(`{"action":"login","target":"owner@example.test","kind":"%s"}`, test.kind)
		rec := captchaRoutePost(r, "192.0.2.10:12345", nil, "local-captcha/challenge", body)
		require.Equal(t, test.status, rec.Code)
		require.Empty(t, rec.Header().Values("Set-Cookie"))
	}
	require.Empty(t, mr.Keys())
}

// Run through both router groups and real Redis commands. Browser state is
// carried exclusively by the HttpOnly cookie issued on the first request.
func TestLocalCaptchaAssistanceAcrossPublicAndReviewerRoutes(t *testing.T) {
	r, client, _ := newLocalCaptchaRouteFixture(t)
	const target = `"action":"login","target":"captcha-user@example.com"`
	var cookie *http.Cookie
	remote := "192.0.2.10:12345"
	post := func(path, body string, want int) map[string]any {
		t.Helper()
		rec := captchaRoutePost(r, remote, cookie, "local-captcha/"+path, body)
		require.Equal(t, want, rec.Code, rec.Body.String())
		require.Equal(t, "no-store", rec.Header().Get("Cache-Control"))
		require.NotContains(t, rec.Body.String(), "captcha-user@example.com")
		if cookies := rec.Result().Cookies(); cookie == nil && len(cookies) > 0 {
			require.Len(t, cookies, 1)
			cookie = cookies[0]
			require.True(t, cookie.HttpOnly)
		}
		var envelope struct {
			Data map[string]any `json:"data"`
		}
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &envelope))
		return envelope.Data
	}
	puzzle := post("challenge", `{`+target+`,"kind":"slide"}`, http.StatusOK)
	require.NotNil(t, cookie)
	require.NotEmpty(t, puzzle["image"])
	require.NotContains(t, puzzle, "token")
	require.NotContains(t, puzzle, "solution")
	puzzleID, ok := puzzle["id"].(string)
	require.True(t, ok)
	wrong := `{` + target + `,"id":"` + puzzleID + `","input":"keyboard","answer":{"x":1}}`
	post("verify", wrong, http.StatusBadRequest)
	post("verify", wrong, http.StatusConflict)
	ticket := post("assistance", `{`+target+`}`, http.StatusOK)
	id, ok := ticket["id"].(string)
	require.True(t, ok)
	statusReq := `{` + target + `,"id":"` + id + `"}`
	require.Equal(t, "pending", post("assistance/status", statusReq, http.StatusOK)["status"])
	const records = "/admin/local-captcha/records"
	decision := records + "/" + id + "/decision"
	const body = `{"approve":true,"reason":"  manual review  "}`
	const jwt = service.AuditAuthMethodJWT
	for _, method := range []string{service.AuditAuthMethodAdminAPIKey, service.AuditAuthMethodMCPOAuth} {
		require.Equal(t, http.StatusForbidden, guardRequest(r, http.MethodGet, records, "", method).Code)
		require.Equal(t, http.StatusForbidden, guardRequest(r, http.MethodPost, decision, body, method).Code)
	}
	for _, bad := range []string{`{"reason":"ok"}`, `{"approve":null,"reason":"ok"}`, `{"approve":false,"reason":"   "}`, `{"approve":true,"reason":"ok","reviewed_by":99}`} {
		require.Equal(t, http.StatusBadRequest, guardRequest(r, http.MethodPost, decision, bad, jwt).Code)
	}
	rec := guardRequest(r, http.MethodPost, decision, body, jwt)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.JSONEq(t, `{"code":0,"message":"success","data":{"status":"approved"}}`, rec.Body.String())
	require.Equal(t, http.StatusConflict, guardRequest(r, http.MethodPost, decision, body, jwt).Code)
	// An approval follows this browser and action across network changes;
	// a different browser or target cannot claim it or consume it first.
	applicant := cookie
	cookie = nil
	post("assistance/status", statusReq, http.StatusConflict)
	cookie = applicant
	post("assistance/status", strings.Replace(statusReq, "captcha-user@", "other@", 1), http.StatusConflict)
	post("assistance/status", strings.Replace(statusReq, "login", "register", 1), http.StatusConflict)
	remote = "198.51.100.14:54321"
	approved := post("assistance/status", statusReq, http.StatusOK)
	require.Equal(t, "approved", approved["status"])
	require.NotEmpty(t, approved["token"])
	post("assistance/status", statusReq, http.StatusConflict)
	rec = guardRequest(r, http.MethodGet, records+"?status=approved&page_size=200", "", jwt)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.Equal(t, "no-store", rec.Header().Get("Cache-Control"))
	for _, secret := range []string{"captcha-user@example.com", cookie.Value, "binding", "token"} {
		require.NotContains(t, rec.Body.String(), secret)
	}
	var list struct {
		Data struct {
			Items []service.LocalCaptchaRecord `json:"items"`
			Total int                          `json:"total"`
			Size  int                          `json:"page_size"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &list))
	require.Equal(t, 100, list.Data.Size)
	require.Equal(t, 1, list.Data.Total)
	require.Len(t, list.Data.Items, 1)
	item := list.Data.Items[0]
	require.Equal(t, id, item.ID)
	require.Equal(t, int64(57), item.ReviewedBy)
	require.Equal(t, "manual review", item.ReviewNote)
	require.NoError(t, client.Close())
	post("challenge", `{`+target+`,"kind":"slide"}`, http.StatusServiceUnavailable)
}

func TestLocalCaptchaBrowserBudgetSurvivesNetworkAndPuzzleChanges(t *testing.T) {
	r, _, mr := newLocalCaptchaRouteFixture(t)
	challenge := func(cookie *http.Cookie, ip, kind string) *httptest.ResponseRecorder {
		body := fmt.Sprintf(`{"action":"login","target":"test@example.com","kind":%q}`, kind)
		return captchaRoutePost(r, ip, cookie, "local-captcha/challenge", body)
	}
	var browser *http.Cookie
	kinds := []string{"slide", "click", "rotate"}
	for i := range 12 {
		rec := challenge(browser, fmt.Sprintf("192.0.2.%d:443", i+1), kinds[i%len(kinds)])
		require.Equal(t, http.StatusOK, rec.Code)
		if browser == nil {
			cookies := rec.Result().Cookies()
			require.Len(t, cookies, 1)
			browser = cookies[0]
		}
	}
	const newNetwork = "198.51.100.10:443"
	limited := challenge(browser, newNetwork, "click")
	require.Equal(t, http.StatusTooManyRequests, limited.Code)
	require.Contains(t, limited.Body.String(), "LOCAL_CAPTCHA_LIMIT")
	// This is the browser's budget, not a lock on the account or the new network.
	require.Equal(t, http.StatusOK, challenge(nil, newNetwork, "click").Code)
	mr.FastForward(time.Minute)
	require.Equal(t, http.StatusOK, challenge(browser, newNetwork, "rotate").Code)
}

func TestLocalCaptchaRecipientBudgetAcrossApprovedBrowsers(t *testing.T) {
	r, _, mr := newLocalCaptchaRouteFixture(t)
	// Each call starts a separate browser flow and obtains a fresh proof via
	// the human reviewer. Registration is off: reaching REGISTRATION_DISABLED
	// proves that the captcha gate passed without enqueueing any email.
	send := func(ip, email string, want int, reason string) {
		t.Helper()
		request := fmt.Sprintf(`{"action":"send_code","target":%q}`, email)
		rec := captchaRoutePost(r, ip, nil, "local-captcha/assistance", request)
		require.Equal(t, http.StatusOK, rec.Code)
		cookies := rec.Result().Cookies()
		require.Len(t, cookies, 1)
		var ticket struct {
			Data service.LocalCaptchaResult `json:"data"`
		}
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &ticket))
		require.NotEmpty(t, ticket.Data.ID)
		decision := "/admin/local-captcha/records/" + ticket.Data.ID + "/decision"
		rec = guardRequest(r, http.MethodPost, decision, `{"approve":true,"reason":"verified by support"}`, service.AuditAuthMethodJWT)
		require.Equal(t, http.StatusOK, rec.Code)
		claim := fmt.Sprintf(`{"action":"send_code","target":%q,"id":%q}`, email, ticket.Data.ID)
		rec = captchaRoutePost(r, ip, cookies[0], "local-captcha/assistance/status", claim)
		require.Equal(t, http.StatusOK, rec.Code)
		var approval struct {
			Data service.LocalCaptchaResult `json:"data"`
		}
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &approval))
		require.Equal(t, "approved", approval.Data.Status)
		require.NotEmpty(t, approval.Data.Token)
		body := fmt.Sprintf(`{"email":%q,"turnstile_token":%q}`, email, approval.Data.Token)
		rec = captchaRoutePost(r, ip, cookies[0], "send-verify-code", body)
		require.Equal(t, want, rec.Code, rec.Body.String())
		require.Contains(t, rec.Body.String(), reason)
	}
	for i := range 3 {
		send(fmt.Sprintf("192.0.2.%d:443", i+1), fmt.Sprintf("inbox+%d@example.com", i), http.StatusForbidden, "REGISTRATION_DISABLED")
	}
	send("198.51.100.10:443", "inbox@example.com", http.StatusTooManyRequests, "LOCAL_CAPTCHA_LIMIT")
	send("198.51.100.10:443", "different@example.com", http.StatusForbidden, "REGISTRATION_DISABLED")
	mr.FastForward(time.Minute)
	send("198.51.100.11:443", "inbox@example.com", http.StatusForbidden, "REGISTRATION_DISABLED")
}
