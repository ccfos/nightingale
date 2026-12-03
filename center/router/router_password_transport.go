package router

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/netip"
	"sync"
	"time"

	"github.com/ccfos/nightingale/v6/models"
	"github.com/ccfos/nightingale/v6/pkg/secu"
	"github.com/ccfos/nightingale/v6/storage"
	"github.com/dgrijalva/jwt-go"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

const (
	passwordChallengeTTL      = 90 * time.Second
	passwordReplayShards      = 16
	defaultLoginReplayEntries = 4096
	defaultWriteReplayEntries = 1024
)

var errPasswordTransport = errors.New("Invalid or expired password submission. Try again.")
var errNoPasswordTransport = errors.New("No password transport is available for this operation. Contact the site administrator.")

const maxPasswordSources = 8192

var (
	loginPasswordCrypto    = make(chan struct{}, 16)
	writePasswordCrypto    = make(chan struct{}, 8)
	passwordLoginSources   = loginSourceTable{entries: make(map[string]loginSourceBudget)}
	passwordReplayCapacity = promauto.NewGaugeVec(prometheus.GaugeOpts{
		Name: "n9e_password_challenge_replay_capacity",
		Help: "Configured replay entries in each password challenge pool and Redis shard.",
	}, []string{"pool", "shard"})
	passwordReplayEntries = promauto.NewGaugeVec(prometheus.GaugeOpts{
		Name: "n9e_password_challenge_replay_entries",
		Help: "Last observed replay entries in each password challenge pool and Redis shard.",
	}, []string{"pool", "shard"})
	passwordTransportRejected = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "n9e_password_transport_rejections_total",
		Help: "Password submissions rejected by rate, concurrency, and replay protection.",
	}, []string{"pool", "reason"})
	passwordShardRejected = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "n9e_password_challenge_shard_rejections_total",
		Help: "Password challenges rejected by a specific Redis shard.",
	}, []string{"pool", "shard", "reason"})
)

type loginSourceBudget struct {
	until     time.Time
	issued    int
	submitted int
}

type loginSourceTable struct {
	sync.Mutex
	entries    map[string]loginSourceBudget
	sweepAfter time.Time
}

func passwordSource(ip netip.Addr) string {
	if !ip.IsValid() {
		return "unknown"
	}
	if ip.Is6() {
		return netip.PrefixFrom(ip, 64).Masked().String()
	}
	return ip.String()
}

func (t *loginSourceTable) allow(source string, now time.Time, limit int, issue bool) bool {
	t.Lock()
	defer t.Unlock()
	budget, exists := t.entries[source]
	if !exists && len(t.entries) >= maxPasswordSources {
		if !now.Before(t.sweepAfter) {
			for key, entry := range t.entries {
				if !now.Before(entry.until) {
					delete(t.entries, key)
				}
			}
			t.sweepAfter = now.Add(time.Second)
		}
		if len(t.entries) >= maxPasswordSources {
			return false
		}
	}
	if !now.Before(budget.until) {
		budget = loginSourceBudget{until: now.Add(time.Second)}
	}
	if issue {
		if budget.issued >= limit {
			return false
		}
		budget.issued++
	} else {
		if budget.submitted >= limit {
			return false
		}
		budget.submitted++
	}
	t.entries[source] = budget
	return true
}

func (rt *Router) allowPasswordLoginSource(c *gin.Context, issue bool) bool {
	limit := rt.HTTP.RSA.LoginRequestsPerSourcePerSecond
	if limit <= 0 {
		limit = 20
	}
	return passwordLoginSources.allow(passwordSource(rt.HTTP.RSA.PasswordLoginSource(c.Request)), time.Now(), limit, issue)
}

// Keep the high watermark in the same Redis Cluster slot as the replay set.
// Reject during a rollback and never expire the replay set by wall clock.
const passwordReplayTime = `
redis.replicate_commands()
local now = tonumber(redis.call("TIME")[1])
local latest = tonumber(redis.call("GET", KEYS[2]) or "0")
if now < latest then
	return {0, -1}
end
if now > latest then
	redis.call("SET", KEYS[2], now)
end
`

const passwordChallengeClock = passwordReplayTime + `
redis.call("ZREMRANGEBYSCORE", KEYS[1], "-inf", now)
local total = redis.call("ZCARD", KEYS[1])
if total >= tonumber(ARGV[1]) then
	return {0, total}
end
if KEYS[3] and redis.call("ZCOUNT", KEYS[3], "(" .. now, "+inf") >= tonumber(ARGV[2]) then
	return {0, total}
end
return {now, total}
`

const consumePasswordChallenge = passwordReplayTime + `
local expires = tonumber(ARGV[2])
if expires <= now or tonumber(ARGV[3]) > now then
	return {0, -1}
end
redis.call("ZREMRANGEBYSCORE", KEYS[1], "-inf", now)
local total = redis.call("ZCARD", KEYS[1])
if redis.call("ZSCORE", KEYS[1], ARGV[1]) then
	return {2, total}
end
if total >= tonumber(ARGV[4]) then
	return {3, total}
end
if KEYS[3] and redis.call("ZCOUNT", KEYS[3], "(" .. now, "+inf") >= tonumber(ARGV[5]) then
	return {4, total}
end
if ARGV[6] == "check" then
	return {1, total}
end
redis.call("ZADD", KEYS[1], expires, ARGV[1])
if KEYS[3] then
	redis.call("ZREMRANGEBYSCORE", KEYS[3], "-inf", now)
	redis.call("ZADD", KEYS[3], expires, ARGV[1])
	redis.call("EXPIRE", KEYS[3], tonumber(ARGV[7]))
end
return {1, total + 1}
`

type passwordChallenge struct {
	Purpose string `json:"purpose"`
	Subject string `json:"subject"`
	jwt.StandardClaims
}

func validPasswordChallengeScope(purpose, subject string) bool {
	if subject == "" || len(subject) > 256 {
		return false
	}
	switch purpose {
	case "login", "create", "reset", "change-old", "change-new", "service-update":
		return true
	}
	return false
}

type passwordReplayBucket struct {
	keys      []string
	pool      string
	shard     string
	capacity  int
	sourceCap int
}

func (rt *Router) passwordReplayBucket(purpose string, shard int, source string) passwordReplayBucket {
	pool, capacity := "write", rt.HTTP.RSA.WriteReplayEntriesPerShard
	if purpose == "login" {
		pool, capacity = "login", rt.HTTP.RSA.LoginReplayEntriesPerShard
		if capacity <= 0 {
			capacity = defaultLoginReplayEntries
		}
	} else if capacity <= 0 {
		capacity = defaultWriteReplayEntries
	}
	namespace := rt.wrapJwtKey(fmt.Sprintf("password-challenges:{%s:%s:%02d}", rt.HTTP.JWTAuth.RedisKeyPrefix, pool, shard))
	bucket := passwordReplayBucket{
		keys: []string{namespace + ":used", namespace + ":clock"},
		pool: pool, shard: fmt.Sprintf("%02d", shard), capacity: capacity, sourceCap: max(1, capacity/8),
	}
	if purpose == "login" {
		digest := sha256.Sum256([]byte(source))
		bucket.keys = append(bucket.keys, namespace+":source:"+hex.EncodeToString(digest[:]))
	}
	return bucket
}

func (rt *Router) passwordReplayShard(id uuid.UUID) int {
	mac := hmac.New(sha256.New, rt.HTTP.RSA.PasswordEnvelope.ChallengeKey())
	mac.Write([]byte("replay-shard"))
	mac.Write(id[:])
	return int(mac.Sum(nil)[0]) % passwordReplayShards
}

func (bucket passwordReplayBucket) observe(entries int64) {
	passwordReplayCapacity.WithLabelValues(bucket.pool, bucket.shard).Set(float64(bucket.capacity))
	if entries >= 0 {
		passwordReplayEntries.WithLabelValues(bucket.pool, bucket.shard).Set(float64(entries))
	}
}

func (rt *Router) signPasswordChallenge(ctx context.Context, purpose, subject, source string) (string, error) {
	var seen [passwordReplayShards]bool
	remaining := passwordReplayShards
	// Assign a shard with room for this source. Clients cannot infer the
	// shard from the published challenge ID.
	for attempt := 0; attempt < 256 && remaining > 0; attempt++ {
		id := uuid.New()
		shard := rt.passwordReplayShard(id)
		if seen[shard] {
			continue
		}
		seen[shard] = true
		remaining--
		bucket := rt.passwordReplayBucket(purpose, shard, source)
		values, err := rt.Redis.Eval(ctx, passwordChallengeClock, bucket.keys, bucket.capacity, bucket.sourceCap).Int64Slice()
		if err != nil {
			return "", err
		}
		now, entries := values[0], values[1]
		bucket.observe(entries)
		if now == 0 {
			passwordShardRejected.WithLabelValues(bucket.pool, bucket.shard, "unavailable_at_issue").Inc()
			continue
		}
		return jwt.NewWithClaims(jwt.SigningMethodHS256, passwordChallenge{
			Purpose: purpose, Subject: subject,
			StandardClaims: jwt.StandardClaims{
				Id: id.String(), IssuedAt: now, ExpiresAt: now + int64(passwordChallengeTTL.Seconds()),
			},
		}).SignedString(rt.passwordChallengeSigningKey())
	}
	return "", errPasswordTransport
}

func (rt *Router) passwordChallengeSigningKey() []byte {
	mac := hmac.New(sha256.New, rt.HTTP.RSA.PasswordEnvelope.ChallengeKey())
	// Old nodes use a different replay store and must not accept these tickets.
	mac.Write([]byte("redis-replay-clock-floor"))
	mac.Write([]byte(storage.EmbeddedRedisEpoch(rt.Redis)))
	return mac.Sum(nil)
}

func withPasswordCrypto(sem chan struct{}, pool string, decrypt func() (string, error)) (string, error) {
	select {
	case sem <- struct{}{}:
		defer func() { <-sem }()
		return decrypt()
	default:
		passwordTransportRejected.WithLabelValues(pool, "crypto_busy").Inc()
		return "", errPasswordTransport
	}
}

func (rt *Router) readPasswordSubmission(c *gin.Context, value, purpose, subject string) (string, error) {
	rsa := rt.HTTP.RSA
	if !rsa.OpenRSA {
		return value, nil
	}
	if len(value) > 8192 {
		return "", errPasswordTransport
	}
	challenge, wrapped := secu.PasswordEnvelopeChallenge(value)
	if wrapped {
		if rsa.PasswordEnvelope == nil || len(challenge) > 2048 || !rsa.PasswordEnvelope.ValidSubmission(value) {
			return "", errPasswordTransport
		}
	} else if purpose != "login" || !secu.ValidLegacyPasswordSubmission(value, rsa.RSAPublicKey) {
		return "", errPasswordTransport
	}

	if purpose == "login" && !rt.allowPasswordLoginSource(c, false) {
		passwordTransportRejected.WithLabelValues("login", "source_rate").Inc()
		return "", errPasswordTransport
	}

	request := c.Request.Context()
	pool, err := models.GetPasswordTransport(rt.Ctx.WithContext(request))
	if err != nil {
		return "", errPasswordTransport
	}
	ready := pool.EnvelopeReady && rsa.PasswordEnvelope != nil && rt.Redis != nil
	if pool.DisableLegacyRSA && !ready {
		return "", errNoPasswordTransport
	}
	if !wrapped {
		if pool.DisableLegacyRSA {
			return "", errPasswordTransport
		}
		clear, err := withPasswordCrypto(loginPasswordCrypto, "login", func() (string, error) {
			return secu.DecryptPassword(value, rsa.RSAPrivateKey, rsa.RSAPassWord, nil)
		})
		if err != nil {
			return "", errPasswordTransport
		}
		return clear, nil
	}
	if !ready {
		return "", errPasswordTransport
	}

	var claims passwordChallenge
	parser := jwt.Parser{ValidMethods: []string{jwt.SigningMethodHS256.Alg()}, SkipClaimsValidation: true}
	token, err := parser.ParseWithClaims(challenge, &claims, func(t *jwt.Token) (interface{}, error) {
		return rt.passwordChallengeSigningKey(), nil
	})
	if err != nil || !token.Valid || claims.Purpose != purpose || claims.Subject != subject ||
		claims.IssuedAt <= 0 || claims.ExpiresAt <= claims.IssuedAt ||
		claims.ExpiresAt-claims.IssuedAt != int64(passwordChallengeTTL.Seconds()) {
		return "", errPasswordTransport
	}
	id, err := uuid.Parse(claims.Id)
	if err != nil || id.String() != claims.Id {
		return "", errPasswordTransport
	}

	bucket := rt.passwordReplayBucket(purpose, rt.passwordReplayShard(id), passwordSource(rsa.PasswordLoginSource(c.Request)))
	if err := rt.checkPasswordChallenge(request, bucket, claims, "check"); err != nil {
		return "", err
	}

	sem := writePasswordCrypto
	if purpose == "login" {
		sem = loginPasswordCrypto
	}
	password, err := withPasswordCrypto(sem, bucket.pool, func() (string, error) {
		return secu.DecryptPassword(value, rsa.RSAPrivateKey, rsa.RSAPassWord, rsa.PasswordEnvelope)
	})
	if err != nil {
		return "", errPasswordTransport
	}
	if err := rt.checkPasswordChallenge(request, bucket, claims, "consume"); err != nil {
		return "", err
	}
	return password, nil
}

func (rt *Router) checkPasswordChallenge(ctx context.Context, bucket passwordReplayBucket, claims passwordChallenge, operation string) error {
	values, err := rt.Redis.Eval(ctx, consumePasswordChallenge, bucket.keys,
		claims.Id, claims.ExpiresAt, claims.IssuedAt, bucket.capacity, bucket.sourceCap,
		operation, int(passwordChallengeTTL.Seconds())+1).Int64Slice()
	if err != nil {
		passwordTransportRejected.WithLabelValues(bucket.pool, "redis_error").Inc()
		return errPasswordTransport
	}
	bucket.observe(values[1])
	var reason string
	switch values[0] {
	case 1:
		return nil
	case 2:
		reason = "replayed"
	case 3:
		reason = "capacity"
	case 4:
		reason = "source_capacity"
	default:
		reason = "expired_future_or_clock_rollback"
	}
	passwordTransportRejected.WithLabelValues(bucket.pool, reason).Inc()
	passwordShardRejected.WithLabelValues(bucket.pool, bucket.shard, reason).Inc()
	return errPasswordTransport
}
