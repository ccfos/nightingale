package models

import (
	"context"
	"os"
	"testing"

	ctxpkg "github.com/ccfos/nightingale/v6/pkg/ctx"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"gorm.io/gorm/schema"
)

func TestLocalAuthUpgradeUsesProvisionedTablesWithProductionNaming(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{NamingStrategy: schema.NamingStrategy{SingularTable: true}})
	require.NoError(t, err)
	conn, err := db.DB()
	require.NoError(t, err)
	conn.SetMaxOpenConns(1)
	t.Cleanup(func() { require.NoError(t, conn.Close()) })
	definitions, err := os.ReadFile("../docker/sqlite.sql")
	require.NoError(t, err)
	_, err = conn.Exec(string(definitions))
	require.NoError(t, err)
	const historical = `{"min_length":12,"max_length":20,"min_types":2}`
	require.NoError(t, db.Create(&Configs{Id: 42, Ckey: PasswordPolicyConfigKey, Cval: historical}).Error)
	c := ctxpkg.NewContext(t.Context(), db, true)
	require.NoError(t, InitLocalAuth(c))
	var archived passwordPolicyArchive
	require.NoError(t, db.First(&archived, 42).Error)
	require.Equal(t, historical, *archived.Cval)
	require.False(t, db.Migrator().HasTable("password_policy_archive"))
	require.False(t, db.Migrator().HasTable("local_auth_state"))
	require.NoError(t, db.Exec("UPDATE local_auth_states SET envelope_v3_ready = true, disable_legacy_rsa = true WHERE id = 1").Error)
	transport, err := GetPasswordTransport(c)
	require.NoError(t, err)
	require.True(t, transport.EnvelopeReady)
	require.True(t, transport.DisableLegacyRSA)
}

func TestWaitingForLocalAuthRespectsDisconnectedRequest(t *testing.T) {
	c := pipelineContext(t, &Configs{})
	started := make(chan struct{})
	release := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- localAuthTransaction(c, func(*ctxpkg.Context) error {
			close(started)
			<-release
			return nil
		})
	}()
	<-started
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	err := localAuthTransaction(c.WithContext(cancelled), func(*ctxpkg.Context) error {
		t.Error("cancelled request acquired the transaction")
		return nil
	})
	close(release)
	require.ErrorIs(t, err, context.Canceled)
	require.NoError(t, <-done)
}
