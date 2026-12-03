package router

import (
	"context"
	"net/http/httptest"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/ccfos/nightingale/v6/models"
	"github.com/ccfos/nightingale/v6/pkg/secu"
	"github.com/ccfos/nightingale/v6/storage"
	"github.com/dgrijalva/jwt-go"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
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
	rt, server := sessionRouter(t)
	now := time.Now().Truncate(time.Second)
	server.SetTime(now)
	exerciseChallengeCapacity(t, rt.Redis, func() { server.SetTime(now.Add(2 * time.Second)) })
}

func TestChallengeConsumptionOnRedis(t *testing.T) {
	addr := os.Getenv("N9E_TEST_REDIS_ADDR")
	if addr == "" {
		t.Skip("N9E_TEST_REDIS_ADDR is not set")
	}
	client := redis.NewClient(&redis.Options{Addr: addr})
	t.Cleanup(func() { require.NoError(t, client.Close()) })
	exerciseChallengeCapacity(t, client, func() { time.Sleep(2 * time.Second) })
}

func exerciseChallengeCapacity(t *testing.T, store storage.Redis, advance func()) {
	t.Helper()
	key := "test-password-transport:" + uuid.NewString()
	t.Cleanup(func() { require.NoError(t, store.Del(context.Background(), key, key+":clock").Err()) })
	keys := []string{key, key + ":clock"}
	values, err := store.Eval(t.Context(), passwordChallengeClock, keys, 1, 1).Int64Slice()
	require.NoError(t, err)
	now := values[0]
	consume := func(id string, expires int64) int {
		result, err := store.Eval(t.Context(), consumePasswordChallenge, keys, id, expires, now, 1, 1, "consume", 91).Int64Slice()
		require.NoError(t, err)
		return int(result[0])
	}
	require.Equal(t, 1, consume("first", now+2))
	require.Equal(t, 2, consume("first", now+2))
	require.Equal(t, 3, consume("second", now+10))
	advance()
	require.Equal(t, 0, consume("first", now+2))
	require.Equal(t, 1, consume("second", now+10))
}

func TestReplayStateAndExpiryIgnoreApplicationClock(t *testing.T) {
	first, server := sessionRouter(t)
	makeEnvelope := testPasswordEnvelope(t, first)
	enablePasswordEnvelope(t, first)
	second := &Router{HTTP: first.HTTP, Redis: first.Redis, Ctx: first.Ctx}
	now := time.Now().Truncate(time.Second)
	server.SetTime(now)
	originalClock := jwt.TimeFunc
	t.Cleanup(func() { jwt.TimeFunc = originalClock })
	submit := func(rt *Router, encrypted string) error {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest("POST", "/login", nil)
		c.Request.RemoteAddr = "192.0.2.125:1234"
		_, err := rt.readPasswordSubmission(c, encrypted, "login", "alice")
		return err
	}

	encrypted := makeEnvelope("example-test-9", "login", "alice")
	jwt.TimeFunc = func() time.Time { return now.Add(3 * time.Minute) }
	require.NoError(t, submit(first, encrypted))
	jwt.TimeFunc = func() time.Time { return now.Add(-3 * time.Minute) }
	require.Error(t, submit(second, encrypted))
	server.SetTime(now.Add(passwordChallengeTTL))
	require.Error(t, submit(second, encrypted))
}

func TestLoginReplayAndCryptoBudgetsLeaveRoomForWrites(t *testing.T) {
	rt, _ := sessionRouter(t)
	rt.HTTP.RSA.LoginReplayEntriesPerShard = 1
	rt.HTTP.RSA.WriteReplayEntriesPerShard = 1
	makeEnvelope := testPasswordEnvelope(t, rt)
	enablePasswordEnvelope(t, rt)

	login := makeEnvelope("example-test-9", "login", "alice")
	for shard := range passwordReplayShards {
		bucket := rt.passwordReplayBucket("login", shard, "")
		now, err := rt.Redis.Time(t.Context()).Result()
		require.NoError(t, err)
		require.NoError(t, rt.Redis.ZAdd(t.Context(), bucket.keys[0],
			redis.Z{Score: float64(now.Unix() + 90), Member: "active"}).Err())
	}
	for range cap(loginPasswordCrypto) {
		loginPasswordCrypto <- struct{}{}
	}
	t.Cleanup(func() {
		for range cap(loginPasswordCrypto) {
			<-loginPasswordCrypto
		}
	})
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest("POST", "/users", nil)
	c.Request.RemoteAddr = "192.0.2.126:1234"
	_, err := rt.readPasswordSubmission(c, login, "login", "alice")
	require.ErrorIs(t, err, errPasswordTransport)
	password, err := rt.readPasswordSubmission(c, makeEnvelope("example-test-9", "reset", "1"), "reset", "1")
	require.NoError(t, err)
	require.Equal(t, "example-test-9", password)
}

func TestPasswordLoginSourceTrustsOnlyConfiguredProxies(t *testing.T) {
	rt, _ := sessionRouter(t)
	rsa := &rt.HTTP.RSA
	rsa.TrustedLoginProxies = []string{"198.51.100.0/24"}
	require.NoError(t, rsa.InitLoginProxies())

	req := httptest.NewRequest("POST", "/login", nil)
	req.RemoteAddr = "192.0.2.80:443"
	req.Header.Set("X-Forwarded-For", "192.0.2.81")
	first := rsa.PasswordLoginSource(req)
	require.Equal(t, "192.0.2.80", first.String())
	now := time.Now()
	table := loginSourceTable{entries: make(map[string]loginSourceBudget)}
	for range 20 {
		require.True(t, table.allow(passwordSource(first), now, 20, false))
	}
	require.False(t, table.allow(passwordSource(first), now, 20, false))

	req.RemoteAddr = "198.51.100.6:443"
	req.Header.Set("X-Forwarded-For", "192.0.2.99, 192.0.2.81, 198.51.100.3")
	second := rsa.PasswordLoginSource(req)
	require.Equal(t, "192.0.2.81", second.String())
	require.True(t, table.allow(passwordSource(second), now, 20, false))
}

func TestPasswordReplayDoesNotReopenAfterClockRollbackAndPruning(t *testing.T) {
	rt, server := sessionRouter(t)
	clock := time.Now().Truncate(time.Second)
	server.SetTime(clock)
	bucket := rt.passwordReplayBucket("login", 0, "test-source")
	claims := passwordChallenge{StandardClaims: jwt.StandardClaims{Id: uuid.NewString(), IssuedAt: clock.Unix(), ExpiresAt: clock.Add(time.Second).Unix()}}
	require.NoError(t, rt.checkPasswordChallenge(t.Context(), bucket, claims, "consume"))
	server.SetTime(clock.Add(2 * time.Second))
	_, err := rt.Redis.Eval(t.Context(), passwordChallengeClock, bucket.keys, bucket.capacity, bucket.sourceCap).Int64Slice()
	require.NoError(t, err)
	require.Zero(t, rt.Redis.ZCard(t.Context(), bucket.keys[0]).Val())
	server.SetTime(clock)
	require.ErrorIs(t, rt.checkPasswordChallenge(t.Context(), bucket, claims, "consume"), errPasswordTransport)
}

func TestLoginChallengesAvoidFullShardsAndReserveRoomAcrossSources(t *testing.T) {
	rt, server := sessionRouter(t)
	_ = testPasswordEnvelope(t, rt)
	now := time.Now().Truncate(time.Second)
	server.SetTime(now)
	rt.HTTP.RSA.LoginReplayEntriesPerShard = 2
	full := rt.passwordReplayBucket("login", 0, "first")
	other := rt.passwordReplayBucket("login", 0, "second")
	claims := passwordChallenge{StandardClaims: jwt.StandardClaims{Id: uuid.NewString(), IssuedAt: now.Unix(), ExpiresAt: now.Add(passwordChallengeTTL).Unix()}}
	require.NoError(t, rt.checkPasswordChallenge(t.Context(), full, claims, "consume"))
	claims.Id = uuid.NewString()
	require.ErrorIs(t, rt.checkPasswordChallenge(t.Context(), full, claims, "consume"), errPasswordTransport)
	require.NoError(t, rt.checkPasswordChallenge(t.Context(), other, claims, "consume"))

	for range 30 {
		raw, err := rt.signPasswordChallenge(t.Context(), "login", "operator", "third")
		require.NoError(t, err)
		var ticket passwordChallenge
		_, _, err = new(jwt.Parser).ParseUnverified(raw, &ticket)
		require.NoError(t, err)
		require.NotZero(t, rt.passwordReplayShard(uuid.MustParse(ticket.Id)))
	}
}

func TestLoginSourceLimitsTrackFullKeysAndSeparateIssueFromConsume(t *testing.T) {
	now := time.Now()
	table := loginSourceTable{entries: make(map[string]loginSourceBudget)}
	for i := range maxPasswordSources {
		source := strconv.Itoa(i)
		require.True(t, table.allow(source, now, 1, true))
		require.False(t, table.allow(source, now, 1, true))
		require.True(t, table.allow(source, now, 1, false))
	}
	require.False(t, table.allow("new", now, 1, false))
	require.True(t, table.allow("new", now.Add(time.Second), 1, true))
	require.Len(t, table.entries, 1)
}
