package router

import (
	"testing"

	"github.com/ccfos/nightingale/v6/models"
	"github.com/ccfos/nightingale/v6/pkg/secu"
	"github.com/stretchr/testify/require"
)

func identityRSAKeys(t *testing.T, rt *Router) []byte {
	t.Helper()
	private, public, err := secu.GenerateRsaKeyPair("test-password")
	require.NoError(t, err)
	rt.HTTP.RSA.OpenRSA = true
	rt.HTTP.RSA.RSAPrivateKey = private
	rt.HTTP.RSA.RSAPublicKey = public
	rt.HTTP.RSA.RSAPassWord = "test-password"
	return public
}

func TestUserAddPost_RSADecryptsPasswordBeforeHashing(t *testing.T) {
	rt := identityRouter(t, &models.User{}, &models.Configs{})
	seedIdentitySalt(t, rt)
	makeEnvelope := testPasswordEnvelope(t, rt)
	enablePasswordEnvelope(t, rt)
	cipher := makeEnvelope("zP7mQ4tK", "create", "alice")
	form := userAddForm{Username: "alice", Password: cipher, Roles: []string{"Viewer"}}

	w := identityRequest(t, rt, rt.userAddPost, form, "0", &models.User{Username: "operator"})

	require.Empty(t, identityReply(t, w, nil))
	var saved models.User
	require.NoError(t, rt.Ctx.DB.First(&saved).Error)
	want, err := models.CryptoPass(rt.Ctx, "zP7mQ4tK")
	require.NoError(t, err)
	require.Equal(t, want, saved.Password)
	require.NotEqual(t, cipher, saved.Password)
	require.Equal(t, "alice", saved.Username)
}

func TestUserAddPost_RSARejectsInvalidCiphertextWithoutCreatingUser(t *testing.T) {
	rt := identityRouter(t, &models.User{}, &models.Configs{})
	identityRSAKeys(t, rt)
	form := userAddForm{Username: "alice", Password: "invalid", Roles: []string{"Viewer"}}

	w := identityRequest(t, rt, rt.userAddPost, form, "0", &models.User{Username: "operator"})

	require.Equal(t, errPasswordTransport.Error(), identityReply(t, w, nil))
	var count int64
	require.NoError(t, rt.Ctx.DB.Model(&models.User{}).Count(&count).Error)
	require.Zero(t, count)
}

func TestUserPasswordPut_RSADecryptsSuppliedPassword(t *testing.T) {
	rt := identityRouter(t, &models.User{}, &models.Configs{})
	seedIdentitySalt(t, rt)
	makeEnvelope := testPasswordEnvelope(t, rt)
	enablePasswordEnvelope(t, rt)
	require.NoError(t, rt.Ctx.DB.Create(&models.User{Id: 1, Username: "alice", Password: "old", Roles: "Viewer"}).Error)
	cipher := makeEnvelope("N3w-p4ssword", "reset", "1")

	w := identityRequest(t, rt, rt.userPasswordPut, userPasswordForm{Password: cipher}, "1", nil)

	require.Empty(t, identityReply(t, w, nil))
	var saved models.User
	require.NoError(t, rt.Ctx.DB.First(&saved, 1).Error)
	want, err := models.CryptoPass(rt.Ctx, "N3w-p4ssword")
	require.NoError(t, err)
	require.Equal(t, want, saved.Password)
	require.Equal(t, "Viewer", saved.Roles)
	require.Equal(t, "operator", saved.UpdateBy)
}

func TestUserProfilePutByService_RSADecryptsPasswordAndUpdatesProfile(t *testing.T) {
	rt := identityRouter(t, &models.User{}, &models.Configs{})
	seedIdentitySalt(t, rt)
	makeEnvelope := testPasswordEnvelope(t, rt)
	enablePasswordEnvelope(t, rt)
	require.NoError(t, rt.Ctx.DB.Create(&models.User{Id: 1, Username: "alice", Password: "old"}).Error)
	cipher := makeEnvelope("N3w-p4ssword", "service-update", "1")
	body := map[string]interface{}{"password": cipher, "roles": []string{"Viewer"}, "nickname": "Alice"}

	w := identityRequest(t, rt, rt.userProfilePutByService, body, "1", &models.User{Username: "operator"})

	require.Empty(t, identityReply(t, w, nil))
	var saved models.User
	require.NoError(t, rt.Ctx.DB.First(&saved, 1).Error)
	want, err := models.CryptoPass(rt.Ctx, "N3w-p4ssword")
	require.NoError(t, err)
	require.Equal(t, want, saved.Password)
	require.Equal(t, "Alice", saved.Nickname)
	require.Equal(t, "Viewer", saved.Roles)
}

func TestUserPasswordWrites_RSARejectsInvalidCiphertextWithoutMutation(t *testing.T) {
	cases := []struct {
		name    string
		service bool
	}{
		{name: "password reset"},
		{name: "service profile", service: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rt := identityRouter(t, &models.User{}, &models.Configs{})
			identityRSAKeys(t, rt)
			original := models.User{Id: 1, Username: "alice", Password: "old", Nickname: "Original", Roles: "Viewer"}
			require.NoError(t, rt.Ctx.DB.Create(&original).Error)
			handler := rt.userPasswordPut
			body := map[string]interface{}{"password": "invalid", "nickname": "Changed", "roles": []string{"Admin"}}
			if tc.service {
				handler = rt.userProfilePutByService
			}

			w := identityRequest(t, rt, handler, body, "1", nil)

			require.Equal(t, errPasswordTransport.Error(), identityReply(t, w, nil))
			var saved models.User
			require.NoError(t, rt.Ctx.DB.First(&saved, 1).Error)
			require.Equal(t, original.Password, saved.Password)
			require.Equal(t, original.Nickname, saved.Nickname)
			require.Equal(t, original.Roles, saved.Roles)
		})
	}
}

func TestSelfPasswordPut_RSADecryptsBothPasswords(t *testing.T) {
	rt := identityRouter(t, &models.User{}, &models.Configs{})
	seedIdentitySalt(t, rt)
	makeEnvelope := testPasswordEnvelope(t, rt)
	enablePasswordEnvelope(t, rt)
	hash, err := models.CryptoPass(rt.Ctx, "old-password")
	require.NoError(t, err)
	user := models.User{Id: 1, Username: "alice", Password: hash}
	require.NoError(t, rt.Ctx.DB.Create(&user).Error)
	oldCipher := makeEnvelope("old-password", "change-old", "1")
	newCipher := makeEnvelope("N3w-p4ssword", "change-new", "1")

	w := identityRequest(t, rt, rt.selfPasswordPut, selfPasswordForm{OldPass: oldCipher, NewPass: newCipher}, "1", &user)

	require.Empty(t, identityReply(t, w, nil))
	var saved models.User
	require.NoError(t, rt.Ctx.DB.First(&saved, 1).Error)
	want, err := models.CryptoPass(rt.Ctx, "N3w-p4ssword")
	require.NoError(t, err)
	require.Equal(t, want, saved.Password)
	require.Equal(t, "alice", saved.UpdateBy)
}

func TestSelfPasswordPut_RSARejectsEitherInvalidPasswordWithoutMutation(t *testing.T) {
	for _, invalidOld := range []bool{false, true} {
		name := "new password"
		if invalidOld {
			name = "old password"
		}
		t.Run(name, func(t *testing.T) {
			rt := identityRouter(t, &models.User{}, &models.Configs{})
			public := identityRSAKeys(t, rt)
			user := models.User{Id: 1, Username: "alice", Password: "original"}
			require.NoError(t, rt.Ctx.DB.Create(&user).Error)
			validCipher, err := secu.EncryptValue("secret", public)
			require.NoError(t, err)
			form := selfPasswordForm{OldPass: validCipher, NewPass: "invalid"}
			if invalidOld {
				form = selfPasswordForm{OldPass: "invalid", NewPass: validCipher}
			}

			w := identityRequest(t, rt, rt.selfPasswordPut, form, "1", &user)

			require.Equal(t, errPasswordTransport.Error(), identityReply(t, w, nil))
			var saved models.User
			require.NoError(t, rt.Ctx.DB.First(&saved, 1).Error)
			require.Equal(t, "original", saved.Password)
		})
	}
}

func TestLoginPost_RSAAuthenticatesDecryptedPassword(t *testing.T) {
	rt, server := sessionRouter(t)
	public := identityRSAKeys(t, rt)
	hash, err := models.CryptoPass(rt.Ctx, "secret")
	require.NoError(t, err)
	require.NoError(t, rt.Ctx.DB.Create(&models.User{Id: 1, Username: "alice", Password: hash}).Error)
	cipher, err := secu.EncryptValue("secret", public)
	require.NoError(t, err)

	w := identityRequest(t, rt, rt.loginPost, loginForm{Username: "alice", Password: cipher}, "0", nil)

	var got struct {
		User         models.User `json:"user"`
		AccessToken  string      `json:"access_token"`
		RefreshToken string      `json:"refresh_token"`
	}
	require.Empty(t, identityReply(t, w, &got))
	require.Equal(t, "alice", got.User.Username)
	require.NotEmpty(t, got.AccessToken)
	require.NotEmpty(t, got.RefreshToken)
	require.Len(t, server.Keys(), 2)
}

func TestLoginPost_RSARejectsInvalidCiphertextWithoutCreatingSession(t *testing.T) {
	rt, server := sessionRouter(t)
	identityRSAKeys(t, rt)
	require.NoError(t, rt.Ctx.DB.Create(&models.User{Id: 1, Username: "alice", Password: "original"}).Error)

	w := identityRequest(t, rt, rt.loginPost, loginForm{Username: "alice", Password: "invalid"}, "0", nil)

	require.Equal(t, "Username or password invalid", identityReply(t, w, nil))
	require.Empty(t, server.Keys())
	var saved models.User
	require.NoError(t, rt.Ctx.DB.First(&saved, 1).Error)
	require.Equal(t, "original", saved.Password)
}
