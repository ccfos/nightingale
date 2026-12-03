package router

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"strings"
	"testing"

	"github.com/alicebob/miniredis/v2"
	"github.com/ccfos/nightingale/v6/models"
	"github.com/ccfos/nightingale/v6/pkg/secu"
	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

func TestLocalPasswordPolicyAppliesImmediatelyToAllWrites(t *testing.T) {
	rt, _ := sessionRouter(t)
	root := models.User{Id: 1, Username: "root", Password: "root.2020", Roles: models.AdminRole}
	require.NoError(t, rt.Ctx.DB.Create(&root).Error)
	require.True(t, models.InitRoot(rt.Ctx))
	require.NoError(t, rt.Ctx.DB.First(&root, 1).Error)

	// This is valid by the default rules and too short after the administrator's change.
	const newPassword = "zP7mQ4tK"
	login := loginForm{Username: root.Username, Password: "root.2020"}
	require.Empty(t, identityReply(t, identityRequest(t, rt, rt.loginPost, login, "1", nil), nil))
	config := models.Configs{
		Ckey: models.PasswordPolicyConfigKey,
		Cval: `{"min_length":12,"max_length":32,"min_types":2,"required_types":["digit"]}`,
	}
	require.Empty(t, identityReply(t, identityRequest(t, rt, rt.configPutByKey, config, "1", &root), nil))
	var policy models.PasswordPolicy
	require.Empty(t, identityReply(t, identityRequest(t, rt, rt.passwordPolicyGet, nil, "1", &root), &policy))
	require.Equal(t, 12, policy.MinLength)

	for _, tc := range []struct {
		name    string
		handler gin.HandlerFunc
		payload interface{}
	}{
		{"create", rt.userAddPost, userAddForm{Username: "alice", Password: newPassword, Roles: []string{"Viewer"}}},
		{"reset", rt.userPasswordPut, userPasswordForm{Password: newPassword}},
		{"self", rt.selfPasswordPut, selfPasswordForm{OldPass: login.Password, NewPass: newPassword}},
		{"service", rt.userProfilePutByService, map[string]interface{}{"password": newPassword, "roles": []string{"Viewer"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := identityRequest(t, rt, tc.handler, tc.payload, "1", &root)
			require.Contains(t, identityReply(t, w, nil), "between 12 and 32")
			require.NotContains(t, w.Body.String(), newPassword)
		})
	}

	require.Empty(t, identityReply(t, identityRequest(t, rt, rt.loginPost, login, "1", nil), nil))
	require.NoError(t, rt.Ctx.DB.First(&root, 1).Error)
	update := selfPasswordForm{OldPass: login.Password, NewPass: "Zek3Wit N6Aq"}
	require.Empty(t, identityReply(t, identityRequest(t, rt, rt.selfPasswordPut, update, "1", &root), nil))
	login.Password = update.NewPass
	require.Empty(t, identityReply(t, identityRequest(t, rt, rt.loginPost, login, "1", nil), nil))
}

func testPasswordEnvelope(t *testing.T, rt *Router) func(string, string, string) string {
	t.Helper()
	if rt.Redis == nil {
		server := miniredis.RunT(t)
		client := redis.NewClient(&redis.Options{Addr: server.Addr()})
		t.Cleanup(func() { require.NoError(t, client.Close()) })
		rt.Redis = client
	}
	rt.HTTP.RSA.OpenRSA = true
	private, publicPEM, err := secu.GenerateRsaKeyPair("")
	require.NoError(t, err)
	rt.HTTP.RSA.PasswordEnvelope, err = secu.ParsePasswordEnvelopeKey(private)
	require.NoError(t, err)
	public, _ := pem.Decode(publicPEM)
	key, err := x509.ParsePKIXPublicKey(public.Bytes)
	require.NoError(t, err)

	return func(clear, purpose, subject string) string {
		t.Helper()
		const prefix = "rsa-oaep-aes-gcm-v3:"
		sessionKey := make([]byte, 32)
		_, err := rand.Read(sessionKey)
		require.NoError(t, err)
		wrappedKey, err := rsa.EncryptOAEP(sha256.New(), rand.Reader, key.(*rsa.PublicKey), sessionKey, nil)
		require.NoError(t, err)
		block, err := aes.NewCipher(sessionKey)
		require.NoError(t, err)
		gcm, err := cipher.NewGCM(block)
		require.NoError(t, err)
		challenge, err := rt.signPasswordChallenge(t.Context(), purpose, subject, "192.0.2.1")
		require.NoError(t, err)
		nonce := make([]byte, gcm.NonceSize())
		_, err = rand.Read(nonce)
		require.NoError(t, err)
		sealed := gcm.Seal(nonce, nonce, []byte(clear), []byte(prefix+challenge))
		return prefix + challenge + "~" + base64.StdEncoding.EncodeToString(wrappedKey) + "." + base64.StdEncoding.EncodeToString(sealed)
	}
}

func enablePasswordEnvelope(t *testing.T, rt *Router) {
	t.Helper()
	require.NoError(t, rt.Ctx.DB.Exec("UPDATE local_auth_states SET envelope_v3_ready = ? WHERE id = 1", true).Error)
}

func TestLocalPasswordPolicyAcceptsFullUnicodePasswordWithRSA(t *testing.T) {
	rt, _ := sessionRouter(t)
	identityRSAKeys(t, rt)
	makeEnvelope := testPasswordEnvelope(t, rt)
	require.NoError(t, models.ConfigsSet(rt.Ctx, models.PasswordPolicyConfigKey, `{"min_length":8,"max_length":64,"min_types":2}`))
	clear := "T" + strings.Repeat("🦉", 63)
	require.Greater(t, len(clear), 245)

	var rsaConfig RSAConfigOutput
	require.Empty(t, identityReply(t, identityRequest(t, rt, rt.rsaConfigGet, nil, "0?purpose=login&subject=alice", nil), &rsaConfig))
	require.Zero(t, rsaConfig.PasswordEnvelopeVersion)
	enablePasswordEnvelope(t, rt)
	require.Empty(t, identityReply(t, identityRequest(t, rt, rt.rsaConfigGet, nil, "0?purpose=login&subject=alice", nil), &rsaConfig))
	require.Equal(t, secu.PasswordEnvelopeVersion, rsaConfig.PasswordEnvelopeVersion)
	require.NotEqual(t, rsaConfig.RSAPublicKey, rsaConfig.PasswordEnvelopePublicKey)
	require.NotEmpty(t, rsaConfig.PasswordChallenge)

	encrypted := makeEnvelope(clear, "create", "alice")
	form := userAddForm{Username: "alice", Password: encrypted, Roles: []string{"Viewer"}}
	w := identityRequest(t, rt, rt.userAddPost, form, "0", &models.User{Username: "operator"})
	require.Empty(t, identityReply(t, w, nil))
	var saved models.User
	require.NoError(t, rt.Ctx.DB.First(&saved).Error)
	want, err := models.CryptoPass(rt.Ctx, clear)
	require.NoError(t, err)
	require.Equal(t, want, saved.Password)

	login := loginForm{Username: "alice", Password: encrypted}
	require.Equal(t, "Username or password invalid", identityReply(t, identityRequest(t, rt, rt.loginPost, login, "0", nil), nil))
	login.Password = makeEnvelope(clear, "login", "bob")
	require.Equal(t, "Username or password invalid", identityReply(t, identityRequest(t, rt, rt.loginPost, login, "0", nil), nil))
	login.Password = makeEnvelope(clear, "login", "alice")
	require.Empty(t, identityReply(t, identityRequest(t, rt, rt.loginPost, login, "0", nil), nil))
	require.Equal(t, "Username or password invalid", identityReply(t, identityRequest(t, rt, rt.loginPost, login, "0", nil), nil))

}

func TestPasswordPolicyRoutesAllowRepairOfInvalidStoredPolicy(t *testing.T) {
	rt := identityRouter(t, &models.Configs{})
	admin := &models.User{Username: "operator", Roles: models.AdminRole}
	config := models.Configs{
		Ckey: models.PasswordPolicyConfigKey,
		Cval: `{"min_length":12,"max_length":64,"min_types":2}`,
	}
	require.NoError(t, models.ConfigsSet(rt.Ctx, config.Ckey, config.Cval))
	require.NoError(t, rt.Ctx.DB.Model(&models.Configs{}).Where("ckey = ?", config.Ckey).UpdateColumn("cval", "").Error)
	require.NoError(t, models.InitLocalAuth(rt.Ctx))
	var reply struct {
		models.PasswordPolicy
		NeedsRepair bool `json:"needs_repair"`
	}
	require.Empty(t, identityReply(t, identityRequest(t, rt, rt.passwordPolicyGet, nil, "0", admin), &reply))
	require.Equal(t, 8, reply.MinLength)
	require.True(t, reply.NeedsRepair)
	require.Empty(t, identityReply(t, identityRequest(t, rt, rt.configPutByKey, config, "0", admin), nil))
	policy, err := models.GetPasswordPolicy(rt.Ctx)
	require.NoError(t, err)
	require.Equal(t, 12, policy.MinLength)
}
