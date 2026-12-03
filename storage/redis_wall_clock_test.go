package storage

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestEmbeddedRedisExpiresKeysOnWallTime(t *testing.T) {
	store, err := NewRedis(RedisConfig{RedisType: "miniredis"})
	require.NoError(t, err)
	t.Cleanup(func() { CloseEmbeddedRedis(store) })
	require.NotEmpty(t, EmbeddedRedisEpoch(store))
	require.NoError(t, store.Set(t.Context(), "lease", "owner", 120*time.Millisecond).Err())
	require.Eventually(t, func() bool {
		return store.Exists(t.Context(), "lease").Val() == 0
	}, time.Second, 20*time.Millisecond)
}
