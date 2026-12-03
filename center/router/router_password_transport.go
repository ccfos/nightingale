package router

import (
	"errors"
	"time"

	"github.com/ccfos/nightingale/v6/models"
	"github.com/ccfos/nightingale/v6/pkg/secu"
	"github.com/dgrijalva/jwt-go"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

const passwordChallengeTTL = 90 * time.Second

var errPasswordTransport = errors.New("Invalid or expired password submission. Try again.")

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
	}).SignedString(rt.HTTP.RSA.PasswordEnvelope.ChallengeKey())
}

func (rt *Router) readPasswordSubmission(c *gin.Context, value, purpose, subject string) (string, error) {
	rsa := rt.HTTP.RSA
	if !rsa.OpenRSA {
		return value, nil
	}

	request := c.Request.Context()
	pool, err := models.GetPasswordTransport(rt.Ctx.WithContext(request))
	if err != nil {
		return "", errPasswordTransport
	}
	challenge, wrapped := secu.PasswordEnvelopeChallenge(value)
	if !wrapped {
		if pool.EnvelopeReady && pool.DisableLegacyRSA {
			return "", errPasswordTransport
		}
		return secu.DecryptPassword(value, rsa.RSAPrivateKey, rsa.RSAPassWord, nil)
	}
	if !pool.EnvelopeReady || rsa.PasswordEnvelope == nil || rt.Redis == nil || len(challenge) > 2048 {
		return "", errPasswordTransport
	}

	var claims passwordChallenge
	token, err := jwt.ParseWithClaims(challenge, &claims, func(t *jwt.Token) (interface{}, error) {
		if t.Method != jwt.SigningMethodHS256 {
			return nil, errPasswordTransport
		}
		return rsa.PasswordEnvelope.ChallengeKey(), nil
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
	ok, err := rt.Redis.SetNX(request, rt.wrapJwtKey("password-challenge:"+claims.Id), "1", remaining).Result()
	if err != nil || !ok {
		return "", errPasswordTransport
	}
	return password, nil
}
