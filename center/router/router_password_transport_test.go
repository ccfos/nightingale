package router

import (
	"testing"
	"time"

	"github.com/ccfos/nightingale/v6/models"
	"github.com/ccfos/nightingale/v6/pkg/secu"
	"github.com/ccfos/nightingale/v6/storage"
	"github.com/stretchr/testify/require"
)

func TestEmbeddedPasswordChallengeDoesNotSurviveStoreRestart(t *testing.T) {
	rt, _ := sessionRouter(t)
	first, err := storage.NewRedis(storage.RedisConfig{RedisType: "miniredis"})
	require.NoError(t, err)
	t.Cleanup(func() { storage.CloseEmbeddedRedis(first) })
	rt.Redis = first
	makeEnvelope := testPasswordEnvelope(t, rt)
	enablePasswordEnvelope(t, rt)
	hash, err := models.CryptoPass(rt.Ctx, "example-test-9")
	require.NoError(t, err)
	require.NoError(t, rt.Ctx.DB.Create(&models.User{Username: "alice", Password: hash}).Error)
	login := loginForm{Username: "alice", Password: makeEnvelope("example-test-9", "login", "alice")}
	require.Empty(t, identityReply(t, identityRequest(t, rt, rt.loginPost, login, "0", nil), nil))
	second, err := storage.NewRedis(storage.RedisConfig{RedisType: "miniredis"})
	require.NoError(t, err)
	t.Cleanup(func() { storage.CloseEmbeddedRedis(second) })
	rt.Redis = second
	require.Equal(t, "Username or password invalid", identityReply(t, identityRequest(t, rt, rt.loginPost, login, "0", nil), nil))
}

func TestRejectedPasswordTransportDoesNotTouchPasswordFailureCounters(t *testing.T) {
	rt, server := sessionRouter(t)
	public := identityRSAKeys(t, rt)
	hash, err := models.CryptoPass(rt.Ctx, "example-test-9")
	require.NoError(t, err)
	require.NoError(t, rt.Ctx.DB.Create(&models.User{Username: "alice", Password: hash}).Error)
	require.NoError(t, models.ConfigsSet(rt.Ctx, "login_fail_count", "300:1"))
	login := loginForm{Username: "alice", Password: "invalid"}
	require.Equal(t, "Username or password invalid", identityReply(t, identityRequest(t, rt, rt.loginPost, login, "0", nil), nil))
	require.Empty(t, server.Keys())
	login.Password, err = secu.EncryptValue("example-test-9", public)
	require.NoError(t, err)
	require.Empty(t, identityReply(t, identityRequest(t, rt, rt.loginPost, login, "0", nil), nil))
	require.NoError(t, rt.Ctx.DB.Exec("UPDATE local_auth_states SET disable_legacy_rsa = true WHERE id = 1").Error)
	require.Equal(t, errNoPasswordTransport.Error(), identityReply(t, identityRequest(t, rt, rt.loginPost, login, "0", nil), nil))
}

func TestChallengeConsumptionIsBoundedAndPrunesExpiredEntries(t *testing.T) {
	rt, _ := sessionRouter(t)
	now := time.Now().Unix()
	consume := func(when int64, id string, expires int64) int {
		n, err := rt.Redis.Eval(t.Context(), consumePasswordChallenge, []string{"challenge-test"}, when, id, expires, 1, 90).Int()
		require.NoError(t, err)
		return n
	}
	require.Equal(t, 1, consume(now, "first", now+1))
	require.Equal(t, 0, consume(now, "first", now+1))
	require.Equal(t, 0, consume(now, "second", now+3))
	require.Equal(t, 1, consume(now+2, "second", now+3))
}
