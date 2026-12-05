package prom

import (
	"os"
	"testing"

	"github.com/ccfos/nightingale/v6/models"
	"github.com/ccfos/nightingale/v6/pkg/ctx"
	"github.com/ccfos/nightingale/v6/pkg/dsauth"
	"github.com/ccfos/nightingale/v6/pkg/prom"

	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestPromClientMapEvictsClientWhenAuthPolicyOrInitFailsOnUpdate(t *testing.T) {
	prevPolicy := dsauth.GetPolicy()
	t.Cleanup(func() {
		dsauth.SetPolicy(prevPolicy)
	})
	for _, env := range []string{"AZURE_CLIENT_ID", "AZURE_TENANT_ID", "AZURE_FEDERATED_TOKEN_FILE"} {
		if prev, ok := os.LookupEnv(env); ok {
			t.Cleanup(func() { _ = os.Setenv(env, prev) })
		} else {
			t.Cleanup(func() { _ = os.Unsetenv(env) })
		}
		_ = os.Unsetenv(env)
	}

	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&models.Datasource{}))

	c := ctx.NewContext(t.Context(), db, true)
	ds := &models.Datasource{
		Name:       "prom-evict-test",
		PluginType: models.PROMETHEUS,
		HTTPJson:   models.HTTP{Url: "https://prom.example.com"},
		AuthJson:   models.Auth{BasicAuth: true, BasicAuthUser: "u", BasicAuthPassword: "p"},
	}
	require.NoError(t, ds.Add(c))
	t.Cleanup(func() {
		PromOptions.Del(ds.Id)
	})

	pc := &PromClientMap{
		ReaderClients: make(map[int64]prom.API),
		WriterClients: make(map[int64]prom.WriterType),
		ctx:           c,
	}

	dsauth.SetPolicy(dsauth.Policy{})
	pc.loadFromDatabase()
	require.False(t, pc.IsNil(ds.Id), "initial client should be loaded")
	_, has := PromOptions.Get(ds.Id)
	require.True(t, has)

	// 1) Auth policy rejects updated ambient SigV4 config: stale client must be evicted.
	ds.AuthJson = models.Auth{
		Config: dsauth.Config{
			Type:  dsauth.TypeSigV4,
			SigV4: &dsauth.SigV4Config{Region: "us-east-1"},
		},
	}
	require.NoError(t, ds.Update(c, "auth", "updated_at"))

	dsauth.SetPolicy(dsauth.Policy{DisableAmbientCredentials: true})
	pc.loadFromDatabase()
	require.True(t, pc.IsNil(ds.Id), "stale client must be evicted when auth violates process policy")
	_, has = PromOptions.Get(ds.Id)
	require.False(t, has, "stale PromOptions must be evicted when auth violates process policy")

	// Restore valid client first.
	dsauth.SetPolicy(dsauth.Policy{})
	pc.loadFromDatabase()
	require.False(t, pc.IsNil(ds.Id), "client should be restored once allowed")

	// 2) Auth passes policy validation but client construction fails (missing AKS workload identity env):
	// stale client must also be evicted on update.
	ds.AuthJson = models.Auth{
		Config: dsauth.Config{
			Type: dsauth.TypeAzure,
			Azure: &dsauth.AzureConfig{
				Cloud:          dsauth.AzurePublic,
				CredentialType: dsauth.AzureCredentialWorkloadIdentity,
			},
		},
	}
	require.NoError(t, ds.Update(c, "auth", "updated_at"))

	pc.loadFromDatabase()
	require.True(t, pc.IsNil(ds.Id), "stale client must be evicted when cloud auth client init fails")
	_, has = PromOptions.Get(ds.Id)
	require.False(t, has, "stale PromOptions must be evicted when cloud auth client init fails")
}
