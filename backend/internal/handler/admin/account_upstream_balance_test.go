package admin

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type balanceAdminStub struct {
	service.AdminService
	groupIDs            []int64
	groupErr            error
	allCalls, pageCalls int
	filters             []any
	ids                 []int64
	filtered            bool
}

func (s *balanceAdminStub) ValidateAccountGroupBindings(_ context.Context, ids []int64) error {
	s.groupIDs = ids
	return s.groupErr
}

func (s *balanceAdminStub) ListAccountsForSchedulerScoreFilter(_ context.Context, platform, kind, status, search string, groupID int64, privacy string) ([]service.Account, error) {
	s.allCalls++
	s.filters = []any{platform, kind, status, search, groupID, privacy}
	return []service.Account{
		{ID: 3, Platform: service.PlatformOpenAI, Credentials: map[string]any{"api_key": "never-return"}},
		{ID: 9, Platform: service.PlatformOpenAI}, {ID: 12, Platform: service.PlatformOpenAI},
	}, nil
}

func (s *balanceAdminStub) ListAccounts(ctx context.Context, _, _ int, _, _, _, _ string, _ int64, _, _, _ string) ([]service.Account, int64, error) {
	s.pageCalls++
	s.ids, s.filtered = service.UpstreamBalanceAccountIDs(ctx)
	if len(s.ids) > 0 {
		return []service.Account{{ID: s.ids[0], Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey}}, int64(len(s.ids)), nil
	}
	return []service.Account{}, 0, nil
}

type balanceServiceStub struct {
	listed            []service.Account
	savedID, testedID int64
	settings          service.UpstreamBalanceSettings
	refreshed         []int64
	err               error
}

func (s *balanceServiceStub) List(_ context.Context, accounts []service.Account) (*service.UpstreamBalanceList, error) {
	s.listed = accounts
	amount := 18.5
	return &service.UpstreamBalanceList{WalletTotal: &amount, WalletCount: 1, Items: []service.UpstreamBalanceItem{
		{AccountID: 3, State: "low"}, {AccountID: 9, State: "off"}, {AccountID: 12, State: "low"},
	}}, s.err
}

func (s *balanceServiceStub) Save(_ context.Context, id int64, settings service.UpstreamBalanceSettings) error {
	s.savedID, s.settings = id, settings
	return s.err
}

func (s *balanceServiceStub) Test(_ context.Context, id int64, settings service.UpstreamBalanceSettings) (*service.UpstreamBalanceReading, error) {
	s.testedID, s.settings = id, settings
	return &service.UpstreamBalanceReading{Kind: "wallet", Unit: "USD"}, s.err
}

func (s *balanceServiceStub) Refresh(_ context.Context, ids []int64) (*service.UpstreamBalanceBatch, error) {
	s.refreshed = ids
	return &service.UpstreamBalanceBatch{Queried: 1, Updated: 1}, s.err
}

func balanceHTTPFixture() (*gin.Engine, *balanceAdminStub, *balanceServiceStub) {
	gin.SetMode(gin.TestMode)
	a, b := &balanceAdminStub{}, &balanceServiceStub{}
	h := &AccountHandler{adminService: a}
	h.SetUpstreamBalanceService(b)
	r := gin.New()
	r.GET("/accounts", h.List)
	r.GET("/accounts/upstream-billing-rates", h.GetUpstreamBillingRates)
	r.GET("/accounts/upstream-balances", h.GetUpstreamBalances)
	r.POST("/accounts/upstream-balances/refresh", h.RefreshUpstreamBalances)
	r.PUT("/accounts/:id/upstream-balance", h.SaveUpstreamBalance)
	r.POST("/accounts/:id/upstream-balance/test", h.TestUpstreamBalance)
	return r, a, b
}

func balanceRequest(t *testing.T, router *gin.Engine, method, suffix, body string, status int) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, "/accounts"+suffix, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	require.Equal(t, status, rec.Code, "%s %s %s", method, suffix, rec.Body.String())
	require.NotContains(t, rec.Body.String(), "never-return")
	return rec
}

func TestUpstreamBalanceListUsesEntireFilteredPoolWithoutProbing(t *testing.T) {
	r, a, b := balanceHTTPFixture()
	rec := balanceRequest(t, r, "GET", "/upstream-balances?page=2&page_size=1&platform=openai&type=apikey&status=active&search=%20example%20&group=8&privacy_mode=%20off%20", "", 200)
	require.Equal(t, "private, no-store", rec.Header().Get("Cache-Control"))
	require.Equal(t, []int64{8}, a.groupIDs)
	require.Equal(t, []any{"openai", "apikey", "active", "example", int64(8), "off"}, a.filters)
	require.Len(t, b.listed, 3)
	require.Zero(t, a.pageCalls)
	require.Nil(t, b.refreshed)
	var body struct {
		Data service.UpstreamBalanceList `json:"data"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
	require.Len(t, body.Data.Items, 3)
	require.Equal(t, 18.5, *body.Data.WalletTotal)
	balanceRequest(t, r, "GET", "/upstream-balances?group=ungrouped", "", 200)
	require.Equal(t, int64(service.AccountListGroupUngrouped), a.filters[4])
	a.groupErr = infraerrors.Forbidden("GROUP_DENIED", "denied")
	balanceRequest(t, r, "GET", "/upstream-balances?group=8", "", 403)
	balanceRequest(t, r, "GET", "/upstream-balances?group=-1", "", 400)
	require.Equal(t, 2, a.allCalls)
}

func TestUpstreamBalanceFilterAppliedBeforePagination(t *testing.T) {
	for _, route := range []string{"", "/upstream-billing-rates"} {
		r, a, _ := balanceHTTPFixture()
		balanceRequest(t, r, "GET", route+"?balance_status=all", "", 200)
		require.False(t, a.filtered)
		require.Zero(t, a.allCalls)
		balanceRequest(t, r, "GET", route+"?balance_status=bad", "", 400)
		require.Equal(t, 1, a.pageCalls)
		require.Zero(t, a.allCalls)
		balanceRequest(t, r, "GET", route+"?balance_status=low&group=8&page=2&page_size=1", "", 200)
		require.True(t, a.filtered)
		require.Equal(t, []int64{3, 12}, a.ids)
		require.Equal(t, []int64{8}, a.groupIDs)
		balanceRequest(t, r, "GET", route+"?balance_status=empty", "", 200)
		require.True(t, a.filtered)
		require.Empty(t, a.ids)
	}
}

func TestUpstreamBalanceFilterReusesMatchingSchedulerPool(t *testing.T) {
	r, a, _ := balanceHTTPFixture()
	balanceRequest(t, r, "GET", "?balance_status=low&include_scheduler_score=1&page_size=1", "", 200)
	require.Equal(t, 1, a.allCalls, "scheduler scores should reuse the balance-filtered pool")
	require.Equal(t, []int64{3, 12}, a.ids)

	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest("GET", "/accounts?balance_status=low", nil)
	h := &AccountHandler{adminService: a, upstreamBalance: &balanceServiceStub{}}
	_, pool, ok := h.accountBalanceFilterContext(c, accountListFilters{}, true)
	require.True(t, ok)
	require.Len(t, pool, 2)
	require.Equal(t, []int64{3, 12}, []int64{pool[0].ID, pool[1].ID})
}

func TestUpstreamBalanceDraftAndSaveAreSeparate(t *testing.T) {
	r, _, b := balanceHTTPFixture()
	body := `{"template":"newapi","version":4,"threshold":1.5,"interval_minutes":15,"user_id":5,"access_token":"never-return","expected_source":"dashboard.example","target_revision":"rev-previous-path"}`
	rec := balanceRequest(t, r, "POST", "/7/upstream-balance/test", body, 200)
	require.Contains(t, rec.Body.String(), `"kind":"wallet"`)
	require.Equal(t, int64(7), b.testedID)
	require.Zero(t, b.savedID)
	require.Equal(t, service.UpstreamBalanceSettings{Template: "newapi", Version: 4, Threshold: 1.5, IntervalMinutes: 15, UserID: 5, AccessToken: "never-return", ExpectedSource: "dashboard.example", TargetRevision: "rev-previous-path"}, b.settings)
	balanceRequest(t, r, "PUT", "/7/upstream-balance", body, 200)
	require.Equal(t, int64(7), b.savedID)
	require.Equal(t, "dashboard.example", b.settings.ExpectedSource)
	require.Equal(t, "rev-previous-path", b.settings.TargetRevision)
	balanceRequest(t, r, "PUT", "/7/upstream-balance", `{"template":"","version":5,"threshold":0,"interval_minutes":0}`, 200)
	require.Equal(t, service.UpstreamBalanceSettings{Version: 5}, b.settings)
}

func TestUpstreamBalanceStaleTargetRevisionRequiresReload(t *testing.T) {
	r, _, b := balanceHTTPFixture()
	b.err = service.ErrUpstreamBalanceChanged
	const body = `{"template":"newapi","version":4,"threshold":0,"interval_minutes":0,"user_id":5,"access_token":"never-return","expected_source":"dashboard.example","target_revision":"old-path"}`
	for _, route := range []struct{ method, path string }{{"PUT", "/7/upstream-balance"}, {"POST", "/7/upstream-balance/test"}} {
		b.settings = service.UpstreamBalanceSettings{}
		resp := balanceRequest(t, r, route.method, route.path, body, 409)
		require.Equal(t, "dashboard.example", b.settings.ExpectedSource)
		require.Equal(t, "old-path", b.settings.TargetRevision)
		require.Contains(t, resp.Body.String(), "UPSTREAM_BALANCE_CHANGED")
		require.NotContains(t, resp.Body.String(), "old-path")
	}
}

func TestUpstreamBalanceRejectsAmbiguousOrOversizedInput(t *testing.T) {
	r, _, b := balanceHTTPFixture()
	const valid = `{"template":"native","version":0,"threshold":0,"interval_minutes":0}`
	for _, body := range []string{
		`{}`, `null`, `{"template":""}`, valid + `{}`, strings.Replace(valid, `"version":0`, `"version":null`, 1),
		strings.Replace(valid, "{", `{"template":"",`, 1), strings.Replace(valid, "{", `{"base_url":"never-return",`, 1),
		strings.Replace(valid, "{", "{\"target_revision\":42,", 1),
		strings.Repeat(" ", 64<<10) + valid,
	} {
		balanceRequest(t, r, "PUT", "/1/upstream-balance", body, 400)
		balanceRequest(t, r, "POST", "/1/upstream-balance/test", body, 400)
	}
	balanceRequest(t, r, "PUT", "/0/upstream-balance", valid, 400)
	balanceRequest(t, r, "POST", "/bad/upstream-balance/test", valid, 400)
	require.Zero(t, b.savedID)
	require.Zero(t, b.testedID)
}

func TestUpstreamBalanceBatchLimitsAndDeduplicates(t *testing.T) {
	r, _, b := balanceHTTPFixture()
	const path = "/upstream-balances/refresh"
	for _, body := range []string{`{}`, `{"account_ids":[]}`, `{"account_ids":[1,-1]}`, `{"account_ids":[0]}`, `{"account_ids":[1,2,3,4,5,6,7,8,9,10,11,12,13]}`, `{"account_ids":[1],"unknown":true}`} {
		balanceRequest(t, r, "POST", path, body, 400)
	}
	require.Nil(t, b.refreshed)
	balanceRequest(t, r, "POST", path, "{\"account_ids\":[1,2,3,4,5,6,7,8,9,10,11,12]}", 200)
	require.Len(t, b.refreshed, 12)
	balanceRequest(t, r, "POST", path, `{"account_ids":[4,2,4]}`, 200)
	require.Equal(t, []int64{4, 2}, b.refreshed)
}

func TestUpstreamBalanceErrorsDoNotExposeProviderDetails(t *testing.T) {
	r, _, b := balanceHTTPFixture()
	const body = `{"template":"native","version":0,"threshold":0,"interval_minutes":0}`
	for _, tc := range []struct {
		err    error
		status int
	}{
		{service.ErrUpstreamBalanceChanged, 409}, {service.ErrUpstreamBalanceUnavailable, 503},
		{&service.UpstreamBalanceProbeError{Code: "unauthorized"}, 502},
		{&service.UpstreamBalanceProbeError{Code: "rate_limited", RetryAfter: 1500 * time.Millisecond}, 429},
		{&service.UpstreamBalanceProbeError{Code: "never-return"}, 502}, {errors.New("never-return"), 500},
		{infraerrors.BadRequest("never-return", "never-return"), 400},
	} {
		b.err = tc.err
		rec := balanceRequest(t, r, "POST", "/7/upstream-balance/test", body, tc.status)
		if tc.status == 429 {
			require.Equal(t, "2", rec.Header().Get("Retry-After"))
		}
	}
}
