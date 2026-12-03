package router

import (
	"crypto/hmac"
	"crypto/sha256"
	"errors"
	"sync"
	"time"

	"github.com/ccfos/nightingale/v6/models"
	"github.com/ccfos/nightingale/v6/pkg/secu"
	"github.com/ccfos/nightingale/v6/storage"
	"github.com/dgrijalva/jwt-go"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

const passwordChallengeTTL = 90 * time.Second
const maxConsumedPasswordChallenges = 16384

var errPasswordTransport = errors.New("Invalid or expired password submission. Try again.")
var errNoPasswordTransport = errors.New("No password transport is available for this operation. Contact the site administrator.")

var passwordTransportAttempts struct {
	sync.Mutex
	until time.Time
	count int
}

func allowPasswordTransport(now time.Time) bool {
	passwordTransportAttempts.Lock()
	defer passwordTransportAttempts.Unlock()
	if !now.Before(passwordTransportAttempts.until) {
		passwordTransportAttempts.until = now.Add(time.Second)
		passwordTransportAttempts.count = 0
	}
	if passwordTransportAttempts.count >= 100 {
		return false
	}
	passwordTransportAttempts.count++
	return true
}

const consumePasswordChallenge = `
redis.call("ZREMRANGEBYSCORE", KEYS[1], "-inf", ARGV[1])
if redis.call("ZSCORE", KEYS[1], ARGV[2]) or redis.call("ZCARD", KEYS[1]) >= tonumber(ARGV[4]) then
	return 0
end
redis.call("ZADD", KEYS[1], ARGV[3], ARGV[2])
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

func (rt *Router) signPasswordChallenge(purpose, subject string) (string, error) {
	now := time.Now()
	return jwt.NewWithClaims(jwt.SigningMethodHS256, passwordChallenge{
		Purpose: purpose, Subject: subject,
		StandardClaims: jwt.StandardClaims{
			Id: uuid.NewString(), IssuedAt: now.Unix(), ExpiresAt: now.Add(passwordChallengeTTL).Unix(),
		},
	}).SignedString(rt.passwordChallengeSigningKey())
}

func (rt *Router) passwordChallengeSigningKey() []byte {
	key := rt.HTTP.RSA.PasswordEnvelope.ChallengeKey()
	epoch := storage.EmbeddedRedisEpoch(rt.Redis)
	if epoch == "" {
		return key
	}
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(epoch))
	return mac.Sum(nil)
}

func (rt *Router) readPasswordSubmission(c *gin.Context, value, purpose, subject string) (string, error) {
	rsa := rt.HTTP.RSA
	if !rsa.OpenRSA {
		return value, nil
	}
	if len(value) > 8192 || !allowPasswordTransport(time.Now()) {
		return "", errPasswordTransport
	}

	request := c.Request.Context()
	pool, err := models.GetPasswordTransport(rt.Ctx.WithContext(request))
	if err != nil {
		return "", errPasswordTransport
	}
	if pool.DisableLegacyRSA && (!pool.EnvelopeReady || rsa.PasswordEnvelope == nil || rt.Redis == nil) {
		return "", errNoPasswordTransport
	}
	challenge, wrapped := secu.PasswordEnvelopeChallenge(value)
	if !wrapped {
		// The old private key is never used at credential-writing endpoints.
		if purpose != "login" || pool.DisableLegacyRSA {
			return "", errPasswordTransport
		}
		clear, err := secu.DecryptPassword(value, rsa.RSAPrivateKey, rsa.RSAPassWord, nil)
		if err != nil {
			return "", errPasswordTransport
		}
		return clear, nil
	}
	if !pool.EnvelopeReady || rsa.PasswordEnvelope == nil || rt.Redis == nil || len(challenge) > 2048 {
		return "", errPasswordTransport
	}

	var claims passwordChallenge
	token, err := jwt.ParseWithClaims(challenge, &claims, func(t *jwt.Token) (interface{}, error) {
		if t.Method != jwt.SigningMethodHS256 {
			return nil, errPasswordTransport
		}
		return rt.passwordChallengeSigningKey(), nil
	})
	if err != nil || !token.Valid || claims.Id == "" || claims.Purpose != purpose || claims.Subject != subject {
		return "", errPasswordTransport
	}
	remaining := time.Until(time.Unix(claims.ExpiresAt, 0))
	if remaining <= 0 || remaining > passwordChallengeTTL {
		return "", errPasswordTransport
	}
	password, err := secu.DecryptPassword(value, rsa.RSAPrivateKey, rsa.RSAPassWord, rsa.PasswordEnvelope)
	if err != nil {
		return "", errPasswordTransport
	}
	remaining = time.Until(time.Unix(claims.ExpiresAt, 0))
	if remaining <= 0 {
		return "", errPasswordTransport
	}
	ok, err := rt.Redis.Eval(request, consumePasswordChallenge, []string{rt.wrapJwtKey("password-challenges:v3")},
		time.Now().Unix(), claims.Id, claims.ExpiresAt, maxConsumedPasswordChallenges, int(passwordChallengeTTL.Seconds())+1).Int()
	if err != nil || ok != 1 || time.Now().Unix() >= claims.ExpiresAt {
		return "", errPasswordTransport
	}
	return password, nil
}
