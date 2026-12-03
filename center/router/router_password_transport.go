package router

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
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

var (
	loginPasswordCrypto  = make(chan struct{}, 16)
	writePasswordCrypto  = make(chan struct{}, 8)
	passwordLoginSources [4096]struct {
		sync.Mutex
		until time.Time
		count int
	}
	passwordReplayCapacity = promauto.NewGaugeVec(prometheus.GaugeOpts{
		Name: "n9e_password_challenge_replay_capacity",
		Help: "Configured replay entries across all Redis shards in each password challenge pool.",
	}, []string{"pool"})
	passwordTransportRejected = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "n9e_password_transport_rejections_total",
		Help: "Password submissions rejected by rate, concurrency, and replay protection.",
	}, []string{"pool", "reason"})
)

func allowPasswordLoginSource(ip netip.Addr, now time.Time) bool {
	peer := "unknown"
	if ip.IsValid() {
		peer = ip.String()
		if ip.Is6() {
			peer = netip.PrefixFrom(ip, 64).Masked().String()
		}
	}
	digest := sha256.Sum256([]byte(peer))
	bucket := &passwordLoginSources[int(binary.BigEndian.Uint16(digest[:2]))%len(passwordLoginSources)]
	bucket.Lock()
	defer bucket.Unlock()
	if !now.Before(bucket.until) {
		bucket.until = now.Add(time.Second)
		bucket.count = 0
	}
	if bucket.count >= 20 {
		return false
	}
	bucket.count++
	return true
}

const passwordChallengeClock = `return tonumber(redis.call("TIME")[1])`

const consumePasswordChallenge = `
redis.replicate_commands()
local now = tonumber(redis.call("TIME")[1])
local expires = tonumber(ARGV[2])
if expires <= now or tonumber(ARGV[3]) > now then
	return 0
end
if redis.call("ZSCORE", KEYS[1], ARGV[1]) then
	return 2
end
if ARGV[6] == "check" then
	return 1
end
redis.call("ZREMRANGEBYSCORE", KEYS[1], "-inf", now)
if redis.call("ZCARD", KEYS[1]) >= tonumber(ARGV[4]) then
	return 3
end
redis.call("ZADD", KEYS[1], expires, ARGV[1])
redis.call("EXPIRE", KEYS[1], ARGV[5])
return 1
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

func (rt *Router) passwordReplayBucket(purpose string, id uuid.UUID) (key, pool string, capacity int) {
	pool, capacity = "write", rt.HTTP.RSA.WriteReplayEntriesPerShard
	if purpose == "login" {
		pool, capacity = "login", rt.HTTP.RSA.LoginReplayEntriesPerShard
		if capacity <= 0 {
			capacity = defaultLoginReplayEntries
		}
	} else if capacity <= 0 {
		capacity = defaultWriteReplayEntries
	}
	// The signed ID chooses a stable shard across nodes and source addresses.
	shard := int(id[0]) % passwordReplayShards
	return rt.wrapJwtKey(fmt.Sprintf("password-challenges:redis-clock:%s:%02d", pool, shard)), pool, capacity
}

func (rt *Router) signPasswordChallenge(ctx context.Context, purpose, subject string) (string, error) {
	id := uuid.New()
	key, _, _ := rt.passwordReplayBucket(purpose, id)
	// Route TIME through the same Redis cluster slot as the eventual consume.
	now, err := rt.Redis.Eval(ctx, passwordChallengeClock, []string{key}).Int64()
	if err != nil {
		return "", err
	}
	return jwt.NewWithClaims(jwt.SigningMethodHS256, passwordChallenge{
		Purpose: purpose, Subject: subject,
		StandardClaims: jwt.StandardClaims{
			Id: id.String(), IssuedAt: now, ExpiresAt: now + int64(passwordChallengeTTL.Seconds()),
		},
	}).SignedString(rt.passwordChallengeSigningKey())
}

func (rt *Router) passwordChallengeSigningKey() []byte {
	mac := hmac.New(sha256.New, rt.HTTP.RSA.PasswordEnvelope.ChallengeKey())
	// Old nodes use a different replay store and must not accept these tickets.
	mac.Write([]byte("redis-clock"))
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

	if purpose == "login" && !allowPasswordLoginSource(rsa.PasswordLoginSource(c.Request), time.Now()) {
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

	key, domain, capacity := rt.passwordReplayBucket(purpose, id)
	passwordReplayCapacity.WithLabelValues(domain).Set(float64(capacity) * passwordReplayShards)
	inputs := []any{claims.Id, claims.ExpiresAt, claims.IssuedAt, capacity, int(passwordChallengeTTL.Seconds()) + 1}
	if err := rt.checkPasswordChallenge(request, key, domain, append(inputs, "check")...); err != nil {
		return "", err
	}

	sem := writePasswordCrypto
	if purpose == "login" {
		sem = loginPasswordCrypto
	}
	password, err := withPasswordCrypto(sem, domain, func() (string, error) {
		return secu.DecryptPassword(value, rsa.RSAPrivateKey, rsa.RSAPassWord, rsa.PasswordEnvelope)
	})
	if err != nil {
		return "", errPasswordTransport
	}
	if err := rt.checkPasswordChallenge(request, key, domain, inputs...); err != nil {
		return "", err
	}
	return password, nil
}

func (rt *Router) checkPasswordChallenge(ctx context.Context, key, domain string, inputs ...any) error {
	ok, err := rt.Redis.Eval(ctx, consumePasswordChallenge, []string{key}, inputs...).Int()
	if err != nil {
		passwordTransportRejected.WithLabelValues(domain, "redis_error").Inc()
		return errPasswordTransport
	}
	switch ok {
	case 1:
		return nil
	case 2:
		passwordTransportRejected.WithLabelValues(domain, "replayed").Inc()
	case 3:
		passwordTransportRejected.WithLabelValues(domain, "capacity").Inc()
	default:
		passwordTransportRejected.WithLabelValues(domain, "expired_or_future").Inc()
	}
	return errPasswordTransport
}
