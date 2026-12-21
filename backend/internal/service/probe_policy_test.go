//go:build unit

package service

import (
	"encoding/json"
	"testing"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/stretchr/testify/require"
)

func TestAdminGroupProbePolicy(t *testing.T) {
	for _, tc := range []struct {
		name           string
		mode           *string
		legacy         *bool
		create, update string
	}{
		{"omitted", nil, nil, "inherit", "mark"},
		{"legacy on", nil, boolPtr(true), "block", "block"},
		{"legacy off", nil, boolPtr(false), "inherit", "inherit"},
		{"inherit", ptrString("inherit"), nil, "inherit", "inherit"},
		{"block", ptrString("block"), nil, "block", "block"},
		{"mark", ptrString("mark"), nil, "mark", "mark"},
		{"mark round trip", ptrString("mark"), boolPtr(false), "mark", "mark"},
		{"block round trip", ptrString("block"), boolPtr(true), "block", "block"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := &groupRepoStubForAdmin{getByID: &Group{ID: 7, ProbeMarkOnly: true}}
			cache := &authCacheInvalidatorStub{}
			svc := &adminServiceImpl{groupRepo: repo, authCacheInvalidator: cache}
			_, err := svc.CreateGroup(t.Context(), &CreateGroupInput{Name: "group", RateMultiplier: 1, ProbePolicy: tc.mode, BlockProbes: tc.legacy})
			require.NoError(t, err)
			require.Equal(t, tc.create, repo.created.ProbePolicyMode())
			require.Equal(t, tc.create, cloneGroupForDuplicate(repo.created, "").ProbePolicyMode())
			_, err = svc.UpdateGroup(t.Context(), 7, &UpdateGroupInput{Name: "edited", ProbePolicy: tc.mode, BlockProbes: tc.legacy})
			require.NoError(t, err)
			require.Equal(t, tc.update, repo.updated.ProbePolicyMode())
			require.Equal(t, tc.update == "mark", repo.updated.ProbeMarkOnly)
			require.Equal(t, []int64{7}, cache.groupIDs)
		})
	}
}

func TestAdminGroupProbePolicyInvalidInput(t *testing.T) {
	for _, tc := range []struct {
		mode   string
		legacy *bool
	}{
		{"", nil}, {"allow", nil}, {"block", boolPtr(false)}, {"inherit", boolPtr(true)}, {"mark", boolPtr(true)},
	} {
		t.Run("policy="+tc.mode, func(t *testing.T) {
			repo := &groupRepoStubForAdmin{getByID: &Group{ID: 1, BlockProbes: true}}
			cache := &authCacheInvalidatorStub{}
			svc := &adminServiceImpl{groupRepo: repo, authCacheInvalidator: cache}
			_, err := svc.CreateGroup(t.Context(), &CreateGroupInput{Name: "group", RateMultiplier: 1, ProbePolicy: &tc.mode, BlockProbes: tc.legacy})
			require.Equal(t, 400, infraerrors.Code(err))
			require.Equal(t, "INVALID_PROBE_POLICY", infraerrors.Reason(err))
			require.Nil(t, repo.created)
			_, err = svc.UpdateGroup(t.Context(), 1, &UpdateGroupInput{ProbePolicy: &tc.mode, BlockProbes: tc.legacy})
			require.Equal(t, 400, infraerrors.Code(err))
			require.Equal(t, "INVALID_PROBE_POLICY", infraerrors.Reason(err))
			require.Nil(t, repo.updated)
			require.Empty(t, cache.groupIDs)
		})
	}
}

func TestGroupProbePolicyAuthSnapshot(t *testing.T) {
	svc := &APIKeyService{}
	key := &APIKey{User: &User{}, Group: &Group{ID: 1, ProbeMarkOnly: true}, Groups: []APIKeyGroupLink{{GroupID: 1, Group: &Group{ID: 1, ProbeMarkOnly: true}}, {GroupID: 2, Group: &Group{ID: 2, BlockProbes: true}}}}
	payload, err := json.Marshal(APIKeyAuthCacheEntry{Snapshot: svc.snapshotFromAPIKey(t.Context(), key)})
	require.NoError(t, err)
	var entry APIKeyAuthCacheEntry
	require.NoError(t, json.Unmarshal(payload, &entry))
	got, used, err := svc.applyAuthCacheEntry("key", &entry)
	require.NoError(t, err)
	require.True(t, used)
	require.Equal(t, "mark", got.Group.ProbePolicyMode())
	require.Equal(t, "mark", got.Groups[0].Group.ProbePolicyMode())
	require.Equal(t, "block", got.Groups[1].Group.ProbePolicyMode())
	entry.Snapshot.Version = 30
	_, used, err = svc.applyAuthCacheEntry("key", &entry)
	require.NoError(t, err)
	require.False(t, used)
}
