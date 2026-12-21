package repository

import (
	"context"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestGroupProbePolicyPersistenceAndAuthProjection(t *testing.T) {
	ctx := context.Background()
	keys, client := newAPIKeyRepoSQLite(t)
	groups := newGroupRepositoryWithSQL(client, nil)
	user := mustCreateAPIKeyRepoUser(t, ctx, client, "probe-policy@example.test")
	group := &service.Group{Name: "probe", Platform: service.PlatformComposite, Status: service.StatusActive, ProbeMarkOnly: true}
	require.NoError(t, groups.Create(ctx, group))
	key := &service.APIKey{UserID: user.ID, Name: "probe", Key: "sk-probe-policy", Status: service.StatusActive, GroupID: &group.ID}
	require.NoError(t, keys.Create(ctx, key))

	for i, mode := range []string{"mark", "block", "inherit", "mark"} {
		if i > 0 {
			group.ProbeMarkOnly = mode == "mark"
			group.BlockProbes = mode == "block"
			require.NoError(t, groups.Update(ctx, group))
		}
		stored, err := groups.GetByIDLite(ctx, group.ID)
		require.NoError(t, err)
		require.Equal(t, mode, stored.ProbePolicyMode())
		auth, err := keys.GetByKeyForAuth(ctx, key.Key)
		require.NoError(t, err)
		require.Equal(t, mode, auth.Group.ProbePolicyMode())
		require.Len(t, auth.Groups, 1)
		require.Equal(t, mode, auth.Groups[0].Group.ProbePolicyMode())
	}
}
