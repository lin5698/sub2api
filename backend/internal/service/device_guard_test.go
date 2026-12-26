//go:build unit

package service

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

type deviceQuotaFullRepo struct {
	UserRepository
	checked []int64
}

func (r *deviceQuotaFullRepo) GuardDeviceLogin(_ context.Context, u *User) error {
	r.checked = append(r.checked, u.ID)
	return ErrDeviceReviewPending
}

func TestDeviceGuardAdminCanReviewWhenBrowserQuotaIsFull(t *testing.T) {
	repo := &deviceQuotaFullRepo{}
	auth := &AuthService{userRepo: repo}
	guard := &GuardContext{Policy: DefaultGuardPolicy()}
	ctx := WithGuardContext(context.Background(), guard)
	one := 1
	guard.Policy.LoginLimit = &one
	guard.Policy.Mode = "enforce"

	require.NoError(t, auth.GuardDeviceLogin(ctx, &User{ID: 7, Role: RoleAdmin, Status: StatusActive}))
	require.ErrorIs(t, auth.GuardDeviceLogin(ctx, &User{ID: 8, Role: RoleUser, Status: StatusActive}), ErrDeviceReviewPending)
	guard.MarkDeviceRegistration(8)
	require.NoError(t, auth.GuardDeviceLogin(ctx, &User{ID: 8, Role: RoleUser, Status: StatusActive}))
	require.ErrorIs(t, auth.GuardDeviceLogin(ctx, &User{ID: 9, Role: RoleUser, Status: StatusActive}), ErrDeviceReviewPending)
	require.Equal(t, []int64{8, 9}, repo.checked)
}
