//go:build unit

package service

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"github.com/DATA-DOG/go-sqlmock"
	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/stretchr/testify/require"
)

func TestUpstreamAuditSamples(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	client := dbent.NewClient(dbent.Driver(entsql.OpenDB(dialect.Postgres, db)))
	defer client.Close()
	svc := NewUsageService(nil, nil, client, nil)
	rows := sqlmock.NewRows([]string{"total", "accounts"}).AddRow(14, `[
	  {"id":1,"name":"A","rate":"0.3000","groups":["Team"],"usd_to_credits":"1234567890.1234567891",
	   "probe":{"status":"ok","fresh_until":"2099-01-01T00:00:00Z","data":{"resolved_rate_multiplier":0.1234567890123456789,"effective_rate_multiplier":0.9}},
	   "samples":[{"base":"1000000.0000000001","charged":"0.0000000001","rate":null,"request_id":"r","id_status":"unique","at":"2026-12-01T01:00:00+08:00"},
	              {"base":"0","charged":"1","rate":"0.0000","request_id":"d","id_status":"duplicate"}]},
	  {"id":2,"name":"B","rate":"1","groups":[],"probe":{"status":"ok","fresh_until":"invalid"},"samples":[]}
	]`)
	mock.ExpectQuery("WITH matched AS").WithArgs("Team", 12, 12).WillReturnRows(rows).RowsWillBeClosed()
	accounts, total, err := svc.UpstreamAudit(context.Background(), "Team", 2, time.Unix(1800000000, 0))
	require.NoError(t, err)
	require.EqualValues(t, 14, total)
	require.Len(t, accounts, 2)
	require.Equal(t, []string{"Team"}, accounts[0].Groups)
	require.Equal(t, "0.1234567890123456789", *accounts[0].Declared)
	require.Nil(t, accounts[1].Declared)
	require.Len(t, accounts[0].Samples, 2)
	first := accounts[0].Samples[0]
	require.Nil(t, first.Rate)
	require.Equal(t, "1000000.0000000001", first.Base)
	require.Equal(t, "0.0000000001", first.Charged)
	require.Equal(t, "0.0000", *accounts[0].Samples[1].Rate)
	require.Equal(t, "duplicate", accounts[0].Samples[1].IDStatus)
	encoded, err := json.Marshal(accounts)
	require.NoError(t, err)
	require.NotContains(t, string(encoded), "probe")
	require.NotContains(t, string(encoded), "purchase_price")
	require.NotContains(t, string(encoded), "sale_price")
	require.Contains(t, string(encoded), `"rate":null`)
	require.Contains(t, string(encoded), `"usd_to_credits":"1234567890.1234567891"`)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestUpstreamAuditInvalidDeclaration(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for _, probe := range []string{
		`null`, `[]`, `{"status":"ok"}`,
		`{"status":"ok","fresh_until":"2026-01-01T00:00:00Z","data":{"resolved_rate_multiplier":1}}`,
		`{"status":"failed","fresh_until":"2099-01-01T00:00:00Z","data":{"resolved_rate_multiplier":1}}`,
		`{"status":"ok","fresh_until":"2099-01-01T00:00:00Z","data":{"effective_rate_multiplier":1}}`,
		`{"status":"ok","fresh_until":"2099-01-01T00:00:00Z","data":{"resolved_rate_multiplier":-1}}`,
		`{"status":"ok","fresh_until":"2099-01-01T00:00:00Z","data":{"resolved_rate_multiplier":"NaN"}}`,
	} {
		require.Nil(t, upstreamAuditDeclared([]byte(probe), now), probe)
	}
}
