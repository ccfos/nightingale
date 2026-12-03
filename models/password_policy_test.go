package models

import (
	"context"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	ctxpkg "github.com/ccfos/nightingale/v6/pkg/ctx"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestDefaultPasswordPolicy(t *testing.T) {
	ctx := pipelineContext(t, &Configs{})
	policy, err := GetPasswordPolicy(ctx)
	require.NoError(t, err)
	require.Equal(t, PasswordPolicy{MinLength: 8, MaxLength: 20, MinTypes: 2, RequiredTypes: []string{}}, policy)

	for _, tc := range []struct {
		name     string
		password string
		reason   string
	}{
		{name: "seven characters", password: "A3gkP7v", reason: "between 8 and 20"},
		{name: "eight characters", password: "A3gkP7vQ"},
		{name: "twenty characters", password: "A3" + strings.Repeat("鸮", 18)},
		{name: "twenty-one characters", password: "A3" + strings.Repeat("鸮", 19), reason: "between 8 and 20"},
		{name: "one type plus spaces", password: "gull rook", reason: "at least 2"},
		{name: "unicode types", password: "Étang 鸮 ٣"},
		{name: "known compromised", password: "PASSWORD12", reason: "compromised"},
		{name: "full match only", password: "Moonlit Password12"},
		{name: "account name", password: "ALICE123", reason: "associated"},
		{name: "product name", password: "Nightingale", reason: "associated"},
		{name: "factory password", password: "root.2020", reason: "associated"},
		{name: "padded factory password", password: "root.2020\u2003", reason: "associated"},
		{name: "padded account name", password: " Alice123 ", reason: "associated"},
		{name: "edge spaces preserved", password: "  A3gkP7vQ  "},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := policy.validate(" Alice123 ", tc.password)
			if tc.reason == "" {
				require.NoError(t, err)
				return
			}
			require.ErrorContains(t, err, tc.reason)
			require.NotContains(t, err.Error(), tc.password)
		})
	}
}

func TestPasswordPolicyConfigValidatesBeforePersisting(t *testing.T) {
	ctx := pipelineContext(t, &Configs{})
	const valid = `{"min_length":12,"max_length":64,"min_types":2,"required_types":["special","digit"]}`
	require.NoError(t, ConfigsSetWithUname(ctx, PasswordPolicyConfigKey, valid, "admin"))
	policy, err := GetPasswordPolicy(ctx)
	require.NoError(t, err)
	require.Equal(t, PasswordPolicy{MinLength: 12, MaxLength: 64, MinTypes: 2, RequiredTypes: []string{"special", "digit"}}, policy)
	require.NoError(t, policy.validate("alice", "3"+strings.Repeat("🦉", 63)))
	require.ErrorContains(t, policy.validate("alice", "Z3RkMvgB4Dhv"), "special")

	for _, invalid := range []string{
		"",
		"null",
		`{"min_length":7,"max_length":20,"min_types":2}`,
		`{"min_length":20,"max_length":19,"min_types":2}`,
		`{"min_length":8,"max_length":65,"min_types":2}`,
		`{"min_length":8,"max_length":20,"min_types":5}`,
		`{"min_length":8,"max_length":20,"min_types":null}`,
		`{"min_length":8,"max_length":20,"min_types":2,"required_types":["emoji"]}`,
		`{"min_length":8,"max_length":20,"min_types":2,"required_types":["digit","digit"]}`,
		valid + " {}",
	} {
		require.Error(t, ConfigsSet(ctx, PasswordPolicyConfigKey, invalid))
	}
	var row Configs
	require.NoError(t, DB(ctx).Where("ckey = ?", PasswordPolicyConfigKey).First(&row).Error)
	require.Error(t, (&Configs{Id: row.Id, Cval: "{}"}).Update(ctx))

	got, err := GetPasswordPolicy(ctx)
	require.NoError(t, err)
	require.Equal(t, policy, got)
}

func TestPasswordMatchesLegacyRSASupplementaryCharacters(t *testing.T) {
	ctx := pipelineContext(t, &Configs{})
	require.NoError(t, ConfigsSet(ctx, SALT, "test-salt"))
	legacy, err := CryptoPass(ctx, "R0ok!\xed\xa0\xbe\xed\xb6\x89")
	require.NoError(t, err)
	matches, err := passwordMatches(ctx, "R0ok!🦉", legacy)
	require.NoError(t, err)
	require.True(t, matches)

	const rawLegacy = "R0ok!\xed\xa0\xbe\xed\xb6\x89"
	standard, err := CryptoPass(ctx, "R0ok!🦉")
	require.NoError(t, err)
	matches, err = passwordMatches(ctx, rawLegacy, standard)
	require.NoError(t, err)
	require.True(t, matches)

	saved, err := CryptoPass(ctx, "R0ok!\xef\xbf\xbd\xed\xa0\xbe\xed\xb6\x89")
	require.NoError(t, err)
	matches, err = passwordMatches(ctx, "R0ok!\xff🦉", saved)
	require.NoError(t, err)
	require.False(t, matches)
}

func TestLegacyRSAWritesRetainOldHashRepresentation(t *testing.T) {
	ctx := pipelineContext(t, &Configs{})
	const legacy = "Rooks99\xed\xa0\xbe\xed\xb6\x89"
	expected, err := CryptoPass(ctx, legacy)
	require.NoError(t, err)
	require.NoError(t, SaveLocalPassword(ctx, "alice", legacy, func(_ *ctxpkg.Context, digest string) error {
		require.Equal(t, expected, digest)
		return nil
	}))
}

func TestPasswordPolicyKeyIsExactWithCaseInsensitiveConfigCollation(t *testing.T) {
	ctx := pipelineContext(t)
	require.NoError(t, DB(ctx).Exec(`CREATE TABLE configs (
		id INTEGER PRIMARY KEY, ckey TEXT COLLATE NOCASE, cval TEXT,
		external INTEGER, encrypted INTEGER, note TEXT,
		create_at INTEGER, create_by TEXT, update_at INTEGER, update_by TEXT
	)`).Error)
	require.NoError(t, InitLocalAuth(ctx))
	otherKey := strings.ToUpper(PasswordPolicyConfigKey)
	require.NoError(t, ConfigsSet(ctx, otherKey, "unrelated"))
	policy, err := GetPasswordPolicy(ctx)
	require.NoError(t, err)
	require.Equal(t, 8, policy.MinLength)

	require.NoError(t, (&Configs{Ckey: PasswordPolicyConfigKey, Cval: `{"min_length":12,"max_length":20,"min_types":2}`}).Add(ctx))
	require.NoError(t, ConfigsSet(ctx, otherKey, "updated"))
	var current Configs
	require.NoError(t, DB(ctx).Where("password_policy_slot = ?", trustedPasswordPolicySlot).First(&current).Error)
	require.NoError(t, (&Configs{Id: current.Id, Cval: `{"min_length":13,"max_length":20,"min_types":2}`}).Update(ctx))
	policy, err = GetPasswordPolicy(ctx)
	require.NoError(t, err)
	require.Equal(t, 13, policy.MinLength)
}

func TestPasswordPolicyMigrationArchivesUntrustedRowsWithoutChangingOtherConfigs(t *testing.T) {
	c := pipelineContext(t, &Configs{})
	const valid = `{"min_length":13,"max_length":20,"min_types":2}`
	previewSlot := 1
	require.NoError(t, DB(c).Create(&[]Configs{
		{Id: 10, Ckey: PasswordPolicyConfigKey, Cval: "unrelated old value"},
		{Id: 11, Ckey: PasswordPolicyConfigKey, Cval: valid},
		{Id: 12, Ckey: PasswordPolicyConfigKey, Cval: valid, PasswordPolicySlot: &previewSlot},
		{Id: 15, Ckey: "legacy_password_policy_10", Cval: "business config"},
	}).Error)
	require.NoError(t, InitLocalAuth(c))
	policy, err := GetPasswordPolicy(c)
	require.NoError(t, err)
	require.Equal(t, 8, policy.MinLength)
	var archived []passwordPolicyArchive
	require.NoError(t, DB(c).Order("id").Find(&archived).Error)
	require.Len(t, archived, 3)
	require.EqualValues(t, 10, archived[0].ID)
	require.Equal(t, "unrelated old value", *archived[0].Cval)
	require.Equal(t, valid, *archived[1].Cval)
	other, err := ConfigsGet(c, "legacy_password_policy_10")
	require.NoError(t, err)
	require.Equal(t, "business config", other)

	require.NoError(t, ConfigsSetWithUname(c, PasswordPolicyConfigKey, valid, "admin"))
	require.NoError(t, InitLocalAuth(c))
	policy, err = GetPasswordPolicy(c)
	require.NoError(t, err)
	require.Equal(t, 13, policy.MinLength)
}

func TestConcurrentInitialPasswordPolicySavesUseOneRow(t *testing.T) {
	dsn := filepath.Join(t.TempDir(), "policy.db") + "?_pragma=busy_timeout%3D5000"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	require.NoError(t, err)
	connections, err := db.DB()
	require.NoError(t, err)
	connections.SetMaxOpenConns(2)
	t.Cleanup(func() { require.NoError(t, connections.Close()) })
	require.NoError(t, db.AutoMigrate(&Configs{}))
	c := ctxpkg.NewContext(context.Background(), db, true)
	require.NoError(t, InitLocalAuth(c))
	var writers sync.WaitGroup
	errors := make(chan error, 2)
	for _, raw := range []string{
		`{"min_length":12,"max_length":20,"min_types":2}`,
		`{"min_length":14,"max_length":20,"min_types":2}`,
	} {
		writers.Go(func() { errors <- ConfigsSet(c, PasswordPolicyConfigKey, raw) })
	}
	writers.Wait()
	close(errors)
	for err := range errors {
		require.NoError(t, err)
	}
	count, err := Count(DB(c).Model(&Configs{}).Where("ckey = ?", PasswordPolicyConfigKey))
	require.NoError(t, err)
	require.EqualValues(t, 1, count)
}
