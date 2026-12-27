//go:build unit

package repository

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"github.com/DATA-DOG/go-sqlmock"
	dbent "github.com/Wei-Shaw/sub2api/ent"
	_ "github.com/Wei-Shaw/sub2api/ent/runtime"
	"github.com/Wei-Shaw/sub2api/internal/pkg/pagination"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/Wei-Shaw/sub2api/migrations"
	"github.com/stretchr/testify/require"
)

func TestUpstreamBalanceRepositoryAccountList(t *testing.T) {
	db := review29MigratedDB(t)
	client := dbent.NewClient(dbent.Driver(entsql.OpenDB(dialect.Postgres, db)))
	repo := newAccountRepositoryWithSQL(client, db, nil)
	review29Exec(t, db, `INSERT INTO accounts(id, name, platform, type) VALUES
		(1, 'Alpha', 'openai', 'apikey'), (2, 'Bravo', 'openai', 'apikey'),
		(3, 'Zulu', 'openai', 'apikey'), (4, 'Delta', 'openai', 'apikey'),
		(5, 'Bravo', 'openai', 'apikey'), (6, 'Charlie', 'openai', 'apikey'),
		(7, 'Echo', 'anthropic', 'apikey'), (8, 'Foxtrot', 'openai', 'apikey');
		UPDATE accounts SET deleted_at = now() WHERE id = 8`)
	ctx := context.Background()
	params := pagination.PaginationParams{Page: 1, PageSize: 2, SortBy: "name", SortOrder: "desc"}
	list := func(ctx context.Context, page int) ([]int64, *pagination.PaginationResult) {
		t.Helper()
		params.Page = page
		accounts, result, err := repo.ListWithFilters(ctx, params, "openai", "", "", "", 0, "")
		require.NoError(t, err)
		ids := make([]int64, 0, len(accounts))
		for _, account := range accounts {
			ids = append(ids, account.ID)
		}
		return ids, result
	}
	ids, result := list(ctx, 1)
	require.Equal(t, int64(6), result.Total)
	require.Equal(t, []int64{3, 4}, ids)
	empty := service.WithUpstreamBalanceAccountIDs(ctx, []int64{})
	ids, result = list(empty, 1)
	require.Empty(t, ids)
	require.Zero(t, result.Total)
	require.Zero(t, result.Pages)
	all, err := repo.ListAllWithFilters(empty, "openai", "", "", "", 0, "")
	require.NoError(t, err)
	require.Len(t, all, 6, "building the filter scope must ignore previously selected balance IDs")

	// More possible matches than PostgreSQL supports as separate bind parameters.
	matched := []int64{1, 2, 5, 6, 7, 8, 2}
	for id := int64(100); id < 66000; id++ {
		matched = append(matched, id)
	}
	filtered := service.WithUpstreamBalanceAccountIDs(ctx, matched)
	for page, expected := range [][]int64{{6, 5}, {2, 1}, {}} {
		ids, result = list(filtered, page+1)
		require.Equal(t, expected, ids)
		require.Equal(t, int64(4), result.Total)
		require.Equal(t, 2, result.Pages)
	}
}

func TestUpstreamBalanceRepositoryReadFailures(t *testing.T) {
	ctx := context.Background()
	db, mock := newSQLMock(t)
	store := NewUpstreamBalanceRepository(db)
	cfgs, err := store.Configs(ctx, nil)
	require.NoError(t, err)
	require.Empty(t, cfgs)
	snapshots, err := store.Snapshots(ctx, nil)
	require.NoError(t, err)
	require.Empty(t, snapshots)

	// A truncated read must not turn a configured account into an unconfigured one.
	cfgRows := sqlmock.NewRows([]string{"account", "version", "template", "source", "binding", "threshold", "minutes", "uid", "sealed"}).
		AddRow(1, 1, "sub2api", "source", "binding", 5, 0, 0, "").
		AddRow(2, 1, "sub2api", "source", "binding", 5, 0, 0, "").RowError(1, sql.ErrConnDone)
	mock.ExpectQuery("FROM account_upstream_balances").WithArgs("{1,2}").WillReturnRows(cfgRows).RowsWillBeClosed()
	cfgs, err = store.Configs(ctx, []int64{1, 2})
	require.ErrorIs(t, err, sql.ErrConnDone)
	require.Nil(t, cfgs)

	// Do not publish an invalid reading as a valid zero balance.
	now := time.Now().UTC()
	snapRows := sqlmock.NewRows([]string{"source", "reading", "check", "success", "retry", "error"}).
		AddRow("a", []byte("{}"), now, now, nil, "").AddRow("b", []byte("{bad"), now, now, nil, "")
	mock.ExpectQuery("FROM upstream_balance_snapshots").WillReturnRows(snapRows).RowsWillBeClosed()
	snapshots, err = store.Snapshots(ctx, []string{"a", "b"})
	require.Error(t, err)
	require.Nil(t, snapshots)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestUpstreamBalanceRepositoryWriteConflicts(t *testing.T) {
	ctx := context.Background()
	db, mock := newSQLMock(t)
	store := NewUpstreamBalanceRepository(db)
	mock.ExpectExec("INSERT INTO account_upstream_balances").WillReturnResult(sqlmock.NewResult(0, 0))
	err := store.SaveConfig(ctx, service.UpstreamBalanceConfig{AccountID: 2}, 3)
	require.ErrorIs(t, err, service.ErrUpstreamBalanceChanged)
	s := service.UpstreamBalanceSnapshot{SourceKey: "a", CheckedAt: time.Now().UTC(), ErrorCode: "timeout"}
	mock.ExpectExec("INSERT INTO upstream_balance_snapshots").WillReturnResult(sqlmock.NewResult(0, 0))
	require.ErrorIs(t, store.SaveSnapshot(ctx, 2, 3, s), service.ErrUpstreamBalanceChanged)
	mock.ExpectExec("INSERT INTO upstream_balance_snapshots").WillReturnError(sql.ErrConnDone)
	require.ErrorIs(t, store.SaveSnapshot(ctx, 2, 3, s), sql.ErrConnDone)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestUpstreamBalanceRepositoryPostgres(t *testing.T) {
	db := review29MigratedDB(t)
	ctx := context.Background()
	store := NewUpstreamBalanceRepository(db)
	review29Exec(t, db, "INSERT INTO accounts(id,name,platform,type) SELECT i,'test-'||i,'openai','apikey' FROM generate_series(1,5) AS i")
	shared := service.UpstreamBalanceConfig{AccountID: 1, Template: "newapi", SourceKey: "shared", Binding: "bound", UserID: 42, EncryptedToken: "sealed", Threshold: 10, IntervalMinutes: 5}
	require.NoError(t, store.SaveConfig(ctx, shared, 0))
	require.ErrorIs(t, store.SaveConfig(ctx, shared, 0), service.ErrUpstreamBalanceChanged)
	shared.AccountID = 2
	require.ErrorIs(t, store.SaveConfig(ctx, shared, 1), service.ErrUpstreamBalanceChanged)
	require.NoError(t, store.SaveConfig(ctx, shared, 0))
	other := service.UpstreamBalanceConfig{AccountID: 3, Template: "sub2api", SourceKey: "single", Binding: "bound", IntervalMinutes: 15}
	require.NoError(t, store.SaveConfig(ctx, other, 0))
	other.AccountID, other.SourceKey, other.IntervalMinutes = 4, "manual", 0
	require.NoError(t, store.SaveConfig(ctx, other, 0))
	other.AccountID, other.SourceKey, other.IntervalMinutes = 5, "deleted", 5
	require.NoError(t, store.SaveConfig(ctx, other, 0))
	review29Exec(t, db, "UPDATE accounts SET deleted_at=now() WHERE id=5")
	require.ErrorIs(t, store.SaveConfig(ctx, other, 1), service.ErrUpstreamBalanceChanged)
	cfgs, err := store.Configs(ctx, []int64{1, 2, 3, 4, 5})
	require.NoError(t, err)
	require.Len(t, cfgs, 4)
	shared.Version = 1
	require.Equal(t, shared, cfgs[2])

	// A second worker must skip a locked representative without picking another
	// account for that wallet. A short source lease bridges the time to the response.
	now := time.Now().UTC().Truncate(time.Second).Add(time.Hour)
	tx, err := db.Begin()
	require.NoError(t, err)
	defer func() { _ = tx.Rollback() }()
	_, err = tx.Exec("SELECT 1 FROM account_upstream_balances WHERE account_id=1 FOR UPDATE")
	require.NoError(t, err)
	shortCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	ids, err := store.ClaimDue(shortCtx, now, 10)
	require.NoError(t, err)
	require.Equal(t, []int64{3}, ids)
	require.NoError(t, tx.Rollback())
	ids, err = store.ClaimDue(ctx, now, 10)
	require.NoError(t, err)
	require.Equal(t, []int64{1}, ids)
	ids, err = store.ClaimDue(ctx, now.Add(time.Second), 10)
	require.NoError(t, err)
	require.Empty(t, ids)

	amount := 128.60
	good := service.UpstreamBalanceSnapshot{SourceKey: "shared", CheckedAt: now, SuccessAt: &now, Reading: &service.UpstreamBalanceReading{Kind: "wallet", Amount: &amount, Unit: "USD"}}
	require.NoError(t, store.SaveSnapshot(ctx, 1, 1, good))
	newer := good
	newer.CheckedAt = now.Add(time.Hour)
	require.ErrorIs(t, store.SaveSnapshot(ctx, 3, 1, newer), service.ErrUpstreamBalanceChanged)
	retry := now.Add(12 * time.Minute)
	failed := service.UpstreamBalanceSnapshot{SourceKey: "shared", CheckedAt: now.Add(time.Minute), RetryAt: &retry, ErrorCode: "rate_limited"}
	require.NoError(t, store.SaveSnapshot(ctx, 2, 1, failed))
	require.ErrorIs(t, store.SaveSnapshot(ctx, 1, 1, good), service.ErrUpstreamBalanceChanged)
	firstError := service.UpstreamBalanceSnapshot{SourceKey: "single", CheckedAt: now, ErrorCode: "timeout"}
	require.NoError(t, store.SaveSnapshot(ctx, 3, 1, firstError))
	firstError.SourceKey = "deleted"
	require.ErrorIs(t, store.SaveSnapshot(ctx, 5, 1, firstError), service.ErrUpstreamBalanceChanged)
	snapshots, err := store.Snapshots(ctx, []string{"shared", "single", "deleted"})
	require.NoError(t, err)
	require.Len(t, snapshots, 2)
	require.Nil(t, snapshots["single"].Reading)
	require.Nil(t, snapshots["single"].SuccessAt)
	require.Equal(t, good.Reading, snapshots["shared"].Reading)
	require.True(t, now.Equal(*snapshots["shared"].SuccessAt))
	require.Equal(t, "rate_limited", snapshots["shared"].ErrorCode)
	require.True(t, retry.Equal(*snapshots["shared"].RetryAt))
	ids, err = store.ClaimDue(ctx, now.Add(9*time.Minute), 10)
	require.NoError(t, err)
	require.Empty(t, ids)
	ids, err = store.ClaimDue(ctx, retry, 10)
	require.NoError(t, err)
	require.Equal(t, []int64{2}, ids, "the second account can take over once the lease and retry window have expired")
	good.CheckedAt, good.SuccessAt = retry, &retry
	require.NoError(t, store.SaveSnapshot(ctx, 2, 1, good))
	ids, err = store.ClaimDue(ctx, retry.Add(2*time.Minute), 10)
	require.NoError(t, err)
	require.Empty(t, ids, "recent shared reading suppresses the other due account")

	shared.Template = ""
	require.NoError(t, store.SaveConfig(ctx, shared, 1))
	require.ErrorIs(t, store.SaveConfig(ctx, shared, 1), service.ErrUpstreamBalanceChanged)
	require.ErrorIs(t, store.SaveSnapshot(ctx, 2, 1, newer), service.ErrUpstreamBalanceChanged)
	cfgs, err = store.Configs(ctx, []int64{2})
	require.NoError(t, err)
	require.Equal(t, int64(2), cfgs[2].Version)
	require.Empty(t, cfgs[2].EncryptedToken)
	require.Empty(t, cfgs[2].SourceKey)
	require.Zero(t, cfgs[2].UserID)
	require.Zero(t, cfgs[2].IntervalMinutes)
	review29Exec(t, db, "UPDATE accounts SET deleted_at=now() WHERE id=1")
	snapshots, err = store.Snapshots(ctx, []string{"shared"})
	require.NoError(t, err)
	require.Empty(t, snapshots)
	ids, err = store.ClaimDue(ctx, retry.Add(time.Hour), 10)
	require.NoError(t, err)
	require.Equal(t, []int64{3}, ids, "disabled, soft-deleted and manual accounts are never scheduled")
}

func TestUpstreamBalanceRepositoryConcurrentEditors(t *testing.T) {
	db := review29MigratedDB(t)
	ctx := context.Background()
	store := NewUpstreamBalanceRepository(db)
	review29Exec(t, db, "INSERT INTO accounts(id,name,platform,type) VALUES(1,'test','openai','apikey')")
	cfg := service.UpstreamBalanceConfig{AccountID: 1, Template: "newapi", SourceKey: "wallet", Binding: "bound", UserID: 42, EncryptedToken: "sealed"}
	require.NoError(t, store.SaveConfig(ctx, cfg, 0))
	// A repeated migration must leave a saved configuration intact.
	migration, err := migrations.FS.ReadFile("277_account_upstream_balances.sql")
	require.NoError(t, err)
	review29Exec(t, db, string(migration))

	start := make(chan struct{})
	results := make(chan error, 2)
	for _, threshold := range []float64{10, 20} {
		edit := cfg
		edit.Threshold = threshold
		go func() {
			<-start
			results <- store.SaveConfig(ctx, edit, 1)
		}()
	}
	close(start)
	first, second := <-results, <-results
	if first != nil {
		first, second = second, first
	}
	require.NoError(t, first)
	require.ErrorIs(t, second, service.ErrUpstreamBalanceChanged)
	cfgs, err := store.Configs(ctx, []int64{1})
	require.NoError(t, err)
	require.Equal(t, int64(2), cfgs[1].Version)
	require.Contains(t, []float64{10, 20}, cfgs[1].Threshold)
	require.Equal(t, "sealed", cfgs[1].EncryptedToken)

	// The source is unchanged. Only the outdated version rejects this response.
	s := service.UpstreamBalanceSnapshot{SourceKey: "wallet", CheckedAt: time.Now(), ErrorCode: "timeout"}
	require.ErrorIs(t, store.SaveSnapshot(ctx, 1, 1, s), service.ErrUpstreamBalanceChanged)
	require.NoError(t, store.SaveSnapshot(ctx, 1, 2, s))
	cfg.Template, cfg.SourceKey = "sub2api", "other"
	require.NoError(t, store.SaveConfig(ctx, cfg, 2))
	cfgs, err = store.Configs(ctx, []int64{1})
	require.NoError(t, err)
	require.Empty(t, cfgs[1].EncryptedToken)
	require.Zero(t, cfgs[1].UserID)
	snapshots, err := store.Snapshots(ctx, []string{"wallet"})
	require.NoError(t, err)
	require.Empty(t, snapshots)
}
