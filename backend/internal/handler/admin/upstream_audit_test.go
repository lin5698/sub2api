//go:build unit

package admin

import (
	"errors"
	"math"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"github.com/DATA-DOG/go-sqlmock"
	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/timezone"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func auditIdentity(role string, userID int64) gin.HandlerFunc {
	return func(c *gin.Context) {
		if userID > 0 {
			c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: userID})
		}
		if role != "" {
			c.Set(string(middleware.ContextKeyUserRole), role)
		}
	}
}

func TestUpstreamAuditHandler(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	client := dbent.NewClient(dbent.Driver(entsql.OpenDB(dialect.Postgres, db)))
	defer client.Close()
	h := NewUsageHandler(service.NewUsageService(nil, nil, client, nil), nil, nil, nil)
	r := gin.New()
	r.Use(auditIdentity(service.RoleAdmin, 1))
	r.GET("/admin/usage/upstream-audit", h.UpstreamAudit(&AccountHandler{cfg: &config.Config{RunMode: config.RunModeStandard}}))
	rows := sqlmock.NewRows([]string{"total", "accounts"}).AddRow(24, `[]`)
	mock.ExpectQuery("WITH matched AS").WithArgs("Team", 12, 98*12).WillReturnRows(rows)
	res := httptest.NewRecorder()
	r.ServeHTTP(res, httptest.NewRequest(http.MethodGet, "/admin/usage/upstream-audit?search=%20Team%20&page=99&page_size=4", nil))
	require.Equal(t, http.StatusOK, res.Code)
	require.Contains(t, res.Header().Get("Cache-Control"), "no-store")
	require.JSONEq(t, `{"code":0,"message":"success","data":{"items":[],"total":24,"page":99,"pages":2,"page_size":12}}`, res.Body.String())

	mock.ExpectQuery("WITH matched AS").WithArgs("", 12, (math.MaxInt/12-1)*12).WillReturnError(errors.New("database unavailable"))
	res = httptest.NewRecorder()
	r.ServeHTTP(res, httptest.NewRequest(http.MethodGet, "/admin/usage/upstream-audit?page_size=1&page="+strconv.Itoa(math.MaxInt), nil))
	require.Equal(t, http.StatusInternalServerError, res.Code)
	require.NotContains(t, res.Body.String(), "database unavailable")
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestUpstreamAuditAccess(t *testing.T) {
	const path = "/api/v1/admin/usage/upstream-audit"
	standard := &AccountHandler{cfg: &config.Config{RunMode: config.RunModeStandard}}
	for _, tc := range []struct {
		name    string
		account *AccountHandler
		role    string
		userID  int64
	}{
		{"anonymous", standard, "", 0},
		{"role without subject", standard, service.RoleAdmin, 0},
		{"non admin", standard, service.RoleUser, 3},
		{"simple mode", &AccountHandler{cfg: &config.Config{RunMode: config.RunModeSimple}}, service.RoleAdmin, 1},
		{"missing mode", &AccountHandler{cfg: &config.Config{}}, service.RoleAdmin, 1},
		{"missing config", &AccountHandler{}, service.RoleAdmin, 1},
		{"missing handler", nil, service.RoleAdmin, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := gin.New()
			r.Use(auditIdentity(tc.role, tc.userID))
			var h *UsageHandler
			r.GET(path, h.UpstreamAudit(tc.account))
			r.GET(path+"/overview", h.UpstreamAuditOverview(tc.account))
			r.PUT(path+"/:id/prices", h.SaveUpstreamAuditPrices(tc.account))
			for _, req := range []*http.Request{
				httptest.NewRequest(http.MethodGet, path, nil),
				httptest.NewRequest(http.MethodGet, path+"/overview", nil),
				httptest.NewRequest(http.MethodPut, path+"/1/prices", nil),
			} {
				res := httptest.NewRecorder()
				r.ServeHTTP(res, req)
				require.Equal(t, http.StatusForbidden, res.Code, req.URL.Path)
				require.Contains(t, res.Header().Get("Cache-Control"), "no-store")
			}
		})
	}
}

func TestUpstreamAuditRange(t *testing.T) {
	now := time.Date(2026, time.February, 28, 16, 30, 0, 0, time.UTC)
	for _, tc := range []struct{ query, start, end string }{
		{"", "2026-03-01T00:00:00+08:00", "2026-03-01T00:30:00+08:00"},
		{"period=today&timezone=America/Los_Angeles", "2026-03-01T00:00:00+08:00", "2026-03-01T00:30:00+08:00"},
		{"period=yesterday", "2026-02-28T00:00:00+08:00", "2026-03-01T00:00:00+08:00"},
		{"period=7d", "2026-02-23T00:00:00+08:00", "2026-03-01T00:30:00+08:00"},
		{"period=month", "2026-03-01T00:00:00+08:00", "2026-03-01T00:30:00+08:00"},
		{"period=all", "", "2026-03-01T00:30:00+08:00"},
		{"period=custom&start_date=2024-02-29&end_date=2024-02-29", "2024-02-29T00:00:00+08:00", "2024-03-01T00:00:00+08:00"},
		{"period=custom&start_date=2026-02-28&end_date=2026-03-15", "2026-02-28T00:00:00+08:00", "2026-03-01T00:30:00+08:00"},
	} {
		t.Run(tc.query, func(t *testing.T) {
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodGet, "/?"+tc.query, nil)
			start, end, err := upstreamAuditRange(c, now)
			require.NoError(t, err)
			if tc.start == "" {
				require.Nil(t, start)
			} else {
				require.Equal(t, tc.start, start.Format(time.RFC3339))
			}
			require.Equal(t, tc.end, end.Format(time.RFC3339))
		})
	}
}

func TestUpstreamAuditOverviewHandler(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	client := dbent.NewClient(dbent.Driver(entsql.OpenDB(dialect.Postgres, db)))
	defer client.Close()
	h := NewUsageHandler(service.NewUsageService(nil, nil, client, nil), nil, nil, nil)
	r := gin.New()
	r.Use(auditIdentity(service.RoleAdmin, 1))
	r.GET("/overview", h.UpstreamAuditOverview(&AccountHandler{cfg: &config.Config{RunMode: config.RunModeStandard}}))
	for _, q := range []string{
		"period=", "period=bad", "period=custom", "period=custom&start_date=2024-02-28", "period=custom&end_date=2024-02-29",
		"period=custom&start_date=2024-2-28&end_date=2024-02-29",
		"period=custom&start_date=2024-02-28&end_date=2024-02-30",
		"period=custom&start_date=2024-03-01&end_date=2024-02-29",
		"period=custom&start_date=9999-01-01&end_date=9999-01-02",
	} {
		res := httptest.NewRecorder()
		r.ServeHTTP(res, httptest.NewRequest(http.MethodGet, "/overview?"+q, nil))
		require.Equal(t, http.StatusBadRequest, res.Code, q)
	}

	zone, err := time.LoadLocation("Asia/Shanghai")
	require.NoError(t, err)
	start := time.Date(2024, 2, 28, 0, 0, 0, 0, zone)
	mock.ExpectQuery("WITH account_usage AS").WithArgs(start, start.AddDate(0, 0, 2), timezone.Name()).
		WillReturnRows(sqlmock.NewRows([]string{"payload"}).AddRow(`{"account_count":13,"requests":61,"cost_requests":60,"charged_credits":"124.5",
			"covered_charged_credits":"100","estimated_profit_credits":"24.5","estimated_margin_pct":"24.5","estimated_cost_usd":"75.5"}`))
	res := httptest.NewRecorder()
	r.ServeHTTP(res, httptest.NewRequest(http.MethodGet, "/overview?period=custom&start_date=2024-02-28&end_date=2024-02-29&timezone=UTC&page=2&search=Team", nil))
	require.Equal(t, http.StatusOK, res.Code)
	require.Contains(t, res.Header().Get("Cache-Control"), "no-store")
	require.Contains(t, res.Body.String(), `"requests":61`)
	require.Contains(t, res.Body.String(), `"charged_credits":"124.5"`)
	require.Contains(t, res.Body.String(), `"covered_charged_credits":"100"`)
	require.Contains(t, res.Body.String(), `"estimated_profit_credits":"24.5"`)
	require.Contains(t, res.Body.String(), `"estimated_margin_pct":"24.5"`)
	require.Contains(t, res.Body.String(), `"estimated_cost_usd":"75.5"`)
	require.NotContains(t, res.Body.String(), "_cny")
	require.NotContains(t, res.Body.String(), "has_sale_price")
	require.NotContains(t, res.Body.String(), "missing_purchase_requests")

	mock.ExpectQuery("WITH account_usage AS").WithArgs(nil, sqlmock.AnyArg(), timezone.Name()).WillReturnError(errors.New("database unavailable"))
	res = httptest.NewRecorder()
	r.ServeHTTP(res, httptest.NewRequest(http.MethodGet, "/overview?period=all", nil))
	require.Equal(t, http.StatusInternalServerError, res.Code)
	require.NotContains(t, res.Body.String(), "database unavailable")
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestUpstreamAuditConversionHandler(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	client := dbent.NewClient(dbent.Driver(entsql.OpenDB(dialect.Postgres, db)))
	defer client.Close()
	h := NewUsageHandler(service.NewUsageService(nil, nil, client, nil), nil, nil, nil)
	r := gin.New()
	r.Use(auditIdentity(service.RoleAdmin, 1))
	r.PUT("/:id/prices", h.SaveUpstreamAuditPrices(&AccountHandler{cfg: &config.Config{RunMode: config.RunModeStandard}}))
	for _, raw := range []string{
		`{}`, `null`, `{"other":null}`, `{"purchase_price":1}`, `{"sale_price":0}`,
		`{"usd_to_credits":1,"purchase_price":null}`, `{"usd_to_credits":null,"sale_price":1}`,
		`{"usd_to_credits":1,"other":null}`, `{"usd_to_credits":1,"usd_to_credits":null}`,
		`{"usd_to_credits":1}{}`, `{"usd_to_credits":true}`, `{"usd_to_credits":""}`,
		`{"usd_to_credits":"00000000001"}`, `{"usd_to_credits":10000000000}`, `{"usd_to_credits":"0.00000000001"}`,
		`{"usd_to_credits":1e-11}`, `{"usd_to_credits":1e2000000000}`, `{"usd_to_credits":"1e-8"}`, `{"usd_to_credits":"NaN"}`,
		`{"usd_to_credits":0}`, `{"usd_to_credits":"0.0000"}`, `{"usd_to_credits":-0.1}`,
	} {
		res := httptest.NewRecorder()
		r.ServeHTTP(res, httptest.NewRequest(http.MethodPut, "/7/prices", strings.NewReader(raw)))
		require.Equal(t, http.StatusBadRequest, res.Code, raw)
	}
	const writeConversion = "INSERT INTO settings .*SELECT 'upstream_audit_usd_to_credits_'"
	for _, tc := range []struct {
		body   string
		stored any
	}{
		{`{"usd_to_credits":"9999999999.9999999999"}`, "9999999999.9999999999"},
		{`{"usd_to_credits":1234567890.1234567891}`, "1234567890.1234567891"},
		{`{"usd_to_credits":"130.2500"}`, "130.2500"},
		{`{"usd_to_credits":1e-10}`, "0.0000000001"},
		{`{"usd_to_credits":null}`, nil},
	} {
		mock.ExpectExec(writeConversion).WithArgs(7, tc.stored).WillReturnResult(sqlmock.NewResult(0, 1))
		res := httptest.NewRecorder()
		r.ServeHTTP(res, httptest.NewRequest(http.MethodPut, "/7/prices", strings.NewReader(tc.body)))
		require.Equal(t, http.StatusOK, res.Code, tc.body)
		require.JSONEq(t, `{"code":0,"message":"success","data":{"id":7}}`, res.Body.String())
	}
	mock.ExpectExec(writeConversion).WithArgs(8, "1").WillReturnResult(sqlmock.NewResult(0, 0))
	res := httptest.NewRecorder()
	r.ServeHTTP(res, httptest.NewRequest(http.MethodPut, "/8/prices", strings.NewReader(`{"usd_to_credits":1}`)))
	require.Equal(t, http.StatusNotFound, res.Code)
	require.NoError(t, mock.ExpectationsWereMet())
}
