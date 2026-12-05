package models

import (
	"encoding/json"
	"testing"

	"github.com/ccfos/nightingale/v6/pkg/dsauth"
	"github.com/ccfos/nightingale/v6/pkg/secu"

	"github.com/stretchr/testify/require"
)

var cloudSecrets = []string{"basic-pass", "aws-secret", "oauth-secret", "azure-secret"}

func cloudAuthDatasource(cfg dsauth.Config) Datasource {
	return Datasource{
		Name:       "amp",
		PluginType: PROMETHEUS,
		HTTPJson:   HTTP{Url: "https://aps-workspaces.us-east-1.amazonaws.com/workspaces/ws-1"},
		AuthJson: Auth{
			BasicAuth: true, BasicAuthUser: "basic-user", BasicAuthPassword: "basic-pass",
			Config: cfg,
		},
	}
}

func TestDatasourceAuthLegacyJSONCompat(t *testing.T) {
	var a Auth
	require.NoError(t, json.Unmarshal([]byte(`{"basic_auth":true,"basic_auth_user":"u","basic_auth_password":"p"}`), &a))
	require.Equal(t, Auth{BasicAuth: true, BasicAuthUser: "u", BasicAuthPassword: "p"}, a)

	// legacy rows keep serializing without the new keys
	b, err := json.Marshal(a)
	require.NoError(t, err)
	require.JSONEq(t, `{"basic_auth":true,"basic_auth_user":"u","basic_auth_password":"p"}`, string(b))
}

func TestDatasourceAuthCloudJSONShape(t *testing.T) {
	raw := `{"basic_auth":false,"basic_auth_user":"","basic_auth_password":"","type":"sigv4",
		"sigv4":{"region":"us-east-1","service_name":"aps","credential_type":"default","role_arn":"arn:aws:iam::1:role/q","external_id":"x"}}`
	var a Auth
	require.NoError(t, json.Unmarshal([]byte(raw), &a))
	require.Equal(t, dsauth.TypeSigV4, a.Type)
	require.Equal(t, "arn:aws:iam::1:role/q", a.SigV4.RoleArn)
}

func TestDatasourceVerifyCloudAuthDropsBasic(t *testing.T) {
	ds := cloudAuthDatasource(dsauth.Config{Type: dsauth.TypeSigV4, SigV4: &dsauth.SigV4Config{Region: "us-east-1"},
		OAuth2: &dsauth.OAuth2Config{ClientSecret: "oauth-secret"}})
	require.NoError(t, ds.Verify())

	require.Empty(t, ds.AuthJson.BasicAuthUser)
	require.Empty(t, ds.AuthJson.BasicAuthPassword)
	require.Nil(t, ds.AuthJson.OAuth2, "sub-configs of other types must not be persisted")
	require.Equal(t, "aps", ds.AuthJson.SigV4.Service)
	require.NotContains(t, ds.Auth, "basic-pass")
	require.NotContains(t, ds.Auth, "oauth-secret")
}

func TestDatasourceVerifyBasicUnchanged(t *testing.T) {
	ds := cloudAuthDatasource(dsauth.Config{})
	ds.HTTPJson.Headers = map[string]string{"Authorization": "Bearer static"}
	require.NoError(t, ds.Verify())
	require.Equal(t, "basic-pass", ds.AuthJson.BasicAuthPassword)
}

func TestDatasourceVerifyRejectsAuthorizationHeaderWithCloudAuth(t *testing.T) {
	ds := cloudAuthDatasource(dsauth.Config{Type: dsauth.TypeOAuth2, OAuth2: &dsauth.OAuth2Config{
		ClientId: "c", ClientSecret: "oauth-secret", TokenURL: "https://idp.example/token"}})
	ds.HTTPJson.Headers = map[string]string{"authorization ": "Bearer static"}
	require.ErrorContains(t, ds.Verify(), "Authorization header")
}

func TestDatasourceVerifyValidatesCloudAuth(t *testing.T) {
	ds := cloudAuthDatasource(dsauth.Config{Type: dsauth.TypeSigV4, SigV4: &dsauth.SigV4Config{}})
	require.ErrorContains(t, ds.Verify(), "region")
}

func TestDatasourceVerifyRejectsUnknownAuthType(t *testing.T) {
	for _, typ := range []string{"kerberos", "oauth", "azuread"} {
		ds := cloudAuthDatasource(dsauth.Config{
			Type:  typ,
			Azure: &dsauth.AzureConfig{TenantId: "t", ClientId: "c", ClientSecret: "azure-secret"},
		})
		require.ErrorContains(t, ds.Verify(), "unknown auth type", "type=%q", typ)
	}
}

func TestDatasourceSecretsNotLeakedWithCloudAuth(t *testing.T) {
	configs := []dsauth.Config{
		{Type: dsauth.TypeSigV4, SigV4: &dsauth.SigV4Config{Region: "r", CredentialType: dsauth.AWSCredentialKeys, AccessKey: "AKID", SecretKey: "aws-secret"}},
		{Type: dsauth.TypeOAuth2, OAuth2: &dsauth.OAuth2Config{ClientId: "c", ClientSecret: "oauth-secret", TokenURL: "https://idp/token"}},
		{Type: dsauth.TypeAzure, Azure: &dsauth.AzureConfig{TenantId: "t", ClientId: "c", ClientSecret: "azure-secret"}},
		{}, // basic only
	}
	for _, cfg := range configs {
		// ClearPlaintext runs after Encrypt, before the list is sent to edge.
		ds := cloudAuthDatasource(cfg)
		require.NoError(t, ds.FE2DB())
		ds.ClearPlaintext()
		payload, err := json.Marshal(ds)
		require.NoError(t, err)
		for _, secret := range cloudSecrets {
			require.NotContains(t, string(payload), secret, "ClearPlaintext type=%q", cfg.Type)
		}

		// RedactSecrets runs before returning datasources to non-admins.
		ds = cloudAuthDatasource(cfg)
		require.NoError(t, ds.FE2DB())
		ds.RedactSecrets()
		payload, err = json.Marshal(ds)
		require.NoError(t, err)
		for _, secret := range cloudSecrets {
			require.NotContains(t, string(payload), secret, "RedactSecrets type=%q", cfg.Type)
		}
	}
}

func TestDatasourceAuthBasicTypeStoredAsLegacy(t *testing.T) {
	ds := cloudAuthDatasource(dsauth.Config{Type: dsauth.TypeBasic})
	require.NoError(t, ds.Verify())
	require.Equal(t, Auth{BasicAuth: true, BasicAuthUser: "basic-user", BasicAuthPassword: "basic-pass"}, ds.AuthJson)
	require.NotContains(t, ds.Auth, `"type"`)
}

func TestDatasourceEncryptDecryptCloudAuthOver245Bytes(t *testing.T) {
	priv, pub, err := secu.GenerateRsaKeyPair("rsa-pass")
	require.NoError(t, err)

	prev := GetRsaConfig()
	t.Cleanup(func() { rsaConfig = prev })
	SetRsaConfig(&RsaConfig{
		OpenRSA:         true,
		PrivateKeyBytes: priv,
		RSAPassWord:     "rsa-pass",
	})

	configs := []struct {
		name string
		cfg  dsauth.Config
	}{
		{
			name: "sigv4-keys-and-role",
			cfg: dsauth.Config{
				Type: dsauth.TypeSigV4,
				SigV4: &dsauth.SigV4Config{
					Region:         "us-east-1",
					Service:        "aps",
					CredentialType: dsauth.AWSCredentialKeys,
					AccessKey:      "AKIAIOSFODNN7EXAMPLE",
					SecretKey:      "wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY",
					RoleArn:        "arn:aws:iam::123456789012:role/n9e-query",
					ExternalId:     "external-id-12345",
					StsEndpoint:    "https://sts.us-east-1.amazonaws.com",
				},
			},
		},
		{
			name: "oauth2-full",
			cfg: dsauth.Config{
				Type: dsauth.TypeOAuth2,
				OAuth2: &dsauth.OAuth2Config{
					ClientId:       "nightingale-metrics-client",
					ClientSecret:   "oauth-secret-super-long-value-1234567890",
					TokenURL:       "https://idp.example.com/realms/prod/protocol/openid-connect/token",
					Scopes:         []string{"metrics.read", "logs.read"},
					EndpointParams: map[string]string{"audience": "mimir"},
				},
			},
		},
		{
			name: "azure-client-secret",
			cfg: dsauth.Config{
				Type: dsauth.TypeAzure,
				Azure: &dsauth.AzureConfig{
					Cloud:          dsauth.AzurePublic,
					CredentialType: dsauth.AzureCredentialClientSecret,
					TenantId:       "12345678-1234-1234-1234-123456789012",
					ClientId:       "87654321-4321-4321-4321-210987654321",
					ClientSecret:   "azure-secret-value-123456789012345678901234",
				},
			},
		},
		{name: "legacy-basic", cfg: dsauth.Config{}},
	}

	for _, tc := range configs {
		t.Run(tc.name, func(t *testing.T) {
			ds := cloudAuthDatasource(tc.cfg)
			require.NoError(t, ds.Verify())
			wantAuth := ds.AuthJson
			if tc.cfg.IsCloud() {
				require.Greater(t, len(ds.Auth), 245, "test should exercise payloads larger than single-block RSA-2048")
			}

			require.NoError(t, ds.Encrypt(true, pub))
			require.NotEmpty(t, ds.AuthEncoded)

			wire, err := json.Marshal(ds)
			require.NoError(t, err)
			for _, secret := range append(cloudSecrets, "EXAMPLEKEY", "oauth-secret-super-long", "azure-secret-value") {
				require.NotContains(t, string(wire), secret)
			}

			var edge Datasource
			require.NoError(t, json.Unmarshal(wire, &edge))
			require.NoError(t, edge.Decrypt())
			require.Equal(t, wantAuth, edge.AuthJson)
		})
	}
}

func TestDatasourceVerifyRejectsSettingsAuthorizationHeaderWithCloudAuth(t *testing.T) {
	cases := []struct {
		name     string
		settings map[string]interface{}
	}{
		{
			name: "victorialogs-map-headers",
			settings: map[string]interface{}{
				"victorialogs.addr":    "https://vlogs.example.com",
				"victorialogs.headers": map[string]interface{}{"Authorization": "Bearer static"},
			},
		},
		{
			name: "opensearch-string-map-headers",
			settings: map[string]interface{}{
				"os.headers": map[string]string{" authorization ": "Basic abc"},
			},
		},
		{
			name: "settings-list-headers",
			settings: map[string]interface{}{
				"os.headers": []interface{}{map[string]interface{}{"key": "Authorization", "value": "Bearer x"}},
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ds := cloudAuthDatasource(dsauth.Config{
				Type: dsauth.TypeOAuth2,
				OAuth2: &dsauth.OAuth2Config{
					ClientId: "c", ClientSecret: "oauth-secret", TokenURL: "https://idp.example/token",
				},
			})
			ds.SettingsJson = tc.settings
			require.ErrorContains(t, ds.Verify(), "Authorization header")
		})
	}
}

func TestDatasourceVerifyCloudAuthDropsSettingsBasic(t *testing.T) {
	ds := cloudAuthDatasource(dsauth.Config{
		Type: dsauth.TypeOAuth2,
		OAuth2: &dsauth.OAuth2Config{
			ClientId: "c", ClientSecret: "oauth-secret", TokenURL: "https://idp.example/token",
		},
	})
	ds.SettingsJson = map[string]interface{}{
		"victorialogs.addr":  "https://vlogs.example.com",
		"victorialogs.basic": map[string]interface{}{"victorialogs.user": "u", "victorialogs.password": "basic-pass"},
		"os.basic":           map[string]interface{}{"os.user": "u", "os.password": "basic-pass"},
	}
	require.NoError(t, ds.Verify())
	require.NotContains(t, ds.SettingsJson, "victorialogs.basic")
	require.NotContains(t, ds.SettingsJson, "os.basic")
	require.NotContains(t, ds.Settings, "basic-pass")
}
