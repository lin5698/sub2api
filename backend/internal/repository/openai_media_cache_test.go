package repository

import (
	"context"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

func TestOpenAIMediaFileRedisLifecycle(t *testing.T) {
	db := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: db.Addr()})
	t.Cleanup(func() { require.NoError(t, client.Close()) })
	writer, ok := NewGatewayCache(client).(service.OpenAIMediaFileCache)
	require.True(t, ok)
	reader, ok := NewGatewayCache(client).(service.OpenAIMediaFileCache)
	require.True(t, ok)
	ctx := context.Background()
	f := &service.OpenAIMediaFile{OpenAIMediaFileInfo: service.OpenAIMediaFileInfo{ID: "file-sub2-demo", Bytes: 123, ExpiresAt: time.Now().Add(time.Minute).Unix()}, UserID: 13, KeyID: 17, GroupID: 2, AccountID: 4, UpstreamID: "file-demo", Origin: "project", Kind: "video"}
	require.NoError(t, writer.SaveMediaFile(ctx, f, time.Minute))
	record, err := reader.LoadMediaFile(ctx, f.ID)
	require.NoError(t, err)
	require.Equal(t, f, record)
	db.FastForward(time.Minute)
	record, err = reader.LoadMediaFile(ctx, f.ID)
	require.NoError(t, err)
	require.Nil(t, record)
	require.NoError(t, writer.SaveMediaFile(ctx, f, time.Minute))
	require.NoError(t, reader.DeleteMediaFile(ctx, f.ID))
	require.Empty(t, db.Keys())

	files := service.OpenAIMediaResponseFiles{UserID: f.UserID, KeyID: f.KeyID, FileIDs: []string{f.ID, "file-sub2-video"}}
	require.NoError(t, writer.SaveMediaResponseFiles(ctx, "openai:media:response:binding", files, time.Hour))
	got, err := reader.LoadMediaResponseFiles(ctx, "openai:media:response:binding")
	require.NoError(t, err)
	require.Equal(t, &files, got)
	db.FastForward(time.Hour)
	got, err = reader.LoadMediaResponseFiles(ctx, "openai:media:response:binding")
	require.NoError(t, err)
	require.Empty(t, got)
}
