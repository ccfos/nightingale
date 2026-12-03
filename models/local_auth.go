package models

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/ccfos/nightingale/v6/pkg/ctx"
	"github.com/ccfos/nightingale/v6/pkg/secu"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/logger"
)

const localAuthID = 1

// Preview builds used slot 1 for both protected writes and imported legacy rows.
// Only this slot certifies that the current protected write path was used.
const trustedPasswordPolicySlot = 2

var (
	localAuthWaiters = make(chan struct{}, 32)
	localAuthGate    = make(chan struct{}, 1)
)

// This singleton is also the transaction lock shared by policy and credential
// writers. Its private key is outside the generic configs API.
type localAuthState struct {
	ID          int    `gorm:"primaryKey;autoIncrement:false"`
	EnvelopePEM string `gorm:"type:text"`
	PasswordTransport
	ReportIdentitySettings
}

func (localAuthState) TableName() string { return "local_auth_states" }

// PasswordTransport is activated by the operator after the entire pool is upgraded.
type PasswordTransport struct {
	EnvelopeReady    bool `gorm:"column:envelope_v3_ready;not null;default:false"`
	DisableLegacyRSA bool `gorm:"not null;default:false"`
}

type ReportIdentitySettings struct {
	ReportStopped  bool   `gorm:"not null;default:false"`
	ReportUsername string `gorm:"type:varchar(191);not null;default:''"`
}

type passwordPolicyArchive struct {
	ID         int64   `gorm:"primaryKey;autoIncrement:false"`
	Ckey       string  `gorm:"type:varchar(191);not null"`
	Cval       *string `gorm:"type:text"`
	ArchivedAt int64
}

func (passwordPolicyArchive) TableName() string { return "password_policy_archives" }

func InitLocalAuth(c *ctx.Context) error {
	db := DB(c)
	schema := db
	if db.Dialector.Name() == "mysql" {
		schema = db.Set("gorm:table_options", "ENGINE=InnoDB")
	}
	for _, table := range []interface{}{&localAuthState{}, &passwordPolicyArchive{}} {
		if !db.Migrator().HasTable(table) {
			if err := schema.Migrator().CreateTable(table); err != nil && !db.Migrator().HasTable(table) {
				return err
			}
		}
	}
	for _, field := range []string{"EnvelopeReady", "DisableLegacyRSA", "ReportStopped", "ReportUsername"} {
		if !db.Migrator().HasColumn(&localAuthState{}, field) {
			if err := db.Migrator().AddColumn(&localAuthState{}, field); err != nil && !db.Migrator().HasColumn(&localAuthState{}, field) {
				return err
			}
		}
	}
	if err := db.Clauses(clause.OnConflict{DoNothing: true}).Create(&localAuthState{ID: localAuthID}).Error; err != nil {
		return err
	}

	m := db.Migrator()
	if !m.HasColumn(&Configs{}, "PasswordPolicySlot") {
		if err := m.AddColumn(&Configs{}, "PasswordPolicySlot"); err != nil && !m.HasColumn(&Configs{}, "PasswordPolicySlot") {
			return err
		}
	}
	if !m.HasIndex(&Configs{}, "uniq_configs_password_policy") {
		if err := m.CreateIndex(&Configs{}, "uniq_configs_password_policy"); err != nil && !m.HasIndex(&Configs{}, "uniq_configs_password_policy") {
			return err
		}
	}

	return withLocalAuthTransaction(c, 30*time.Second, func(tx *ctx.Context) error {
		var rows []Configs
		db := DB(tx)
		query := builtinConfigByKey(db.Model(&Configs{}), PasswordPolicyConfigKey)
		if db.Dialector.Name() != "sqlite" {
			query = query.Clauses(clause.Locking{Strength: "UPDATE"})
		}
		if err := query.Find(&rows).Error; err != nil {
			return err
		}

		for _, row := range rows {
			if row.PasswordPolicySlot != nil && *row.PasswordPolicySlot == trustedPasswordPolicySlot {
				if _, err := parsePasswordPolicy(row.Cval); err == nil {
					continue
				}
			}
			// Unslotted data predates protected writes, even if it parses as a policy.
			var original struct{ Cval *string }
			if err := db.Model(&Configs{}).Select("cval").Where("id = ?", row.Id).Take(&original).Error; err != nil {
				return err
			}
			archive := passwordPolicyArchive{ID: row.Id, Ckey: row.Ckey, Cval: original.Cval, ArchivedAt: time.Now().Unix()}
			if err := db.Create(&archive).Error; err != nil {
				return fmt.Errorf("archive password policy config %d: %w", row.Id, err)
			}
			if err := db.Delete(&Configs{}, row.Id).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

func localAuthTransaction(c *ctx.Context, run func(*ctx.Context) error) error {
	return withLocalAuthTransaction(c, 5*time.Second, run)
}

// WithLocalAuthTransaction serializes writes to managed local identities.
func WithLocalAuthTransaction(c *ctx.Context, run func(*ctx.Context) error) error {
	return localAuthTransaction(c, run)
}

func withLocalAuthTransaction(c *ctx.Context, limit time.Duration, run func(*ctx.Context) error) error {
	parent := c.Ctx
	if parent == nil {
		parent = context.Background()
	}
	request, cancel := context.WithTimeout(parent, limit)
	defer cancel()
	select {
	case localAuthWaiters <- struct{}{}:
		defer func() { <-localAuthWaiters }()
	default:
		return errors.New("Local authentication is busy. Try again shortly.")
	}
	select {
	case localAuthGate <- struct{}{}:
		defer func() { <-localAuthGate }()
	case <-request.Done():
		return request.Err()
	}
	return DB(c).WithContext(request).Transaction(func(tx *gorm.DB) error {
		// A write locks this row on server databases and acquires the write
		// transaction before any read on SQLite.
		if err := tx.Model(&localAuthState{}).Where("id = ?", localAuthID).
			UpdateColumn("id", gorm.Expr("id")).Error; err != nil {
			return err
		}
		next := *c
		next.DB = tx
		next.Ctx = request
		return run(&next)
	})
}

func GetPasswordTransport(c *ctx.Context) (PasswordTransport, error) {
	var state localAuthState
	err := DB(c).WithContext(c.Ctx).Select("envelope_v3_ready", "disable_legacy_rsa").
		First(&state, localAuthID).Error
	return state.PasswordTransport, err
}

func GetReportIdentitySettings(c *ctx.Context) (ReportIdentitySettings, error) {
	var state localAuthState
	err := DB(c).WithContext(c.Ctx).Select("report_stopped", "report_username").First(&state, localAuthID).Error
	if state.ReportUsername == "" {
		state.ReportUsername = ReportServiceUsername
	}
	return state.ReportIdentitySettings, err
}

func StopReportIdentity(c *ctx.Context) error {
	return DB(c).Model(&localAuthState{}).Where("id = ?", localAuthID).UpdateColumn("report_stopped", true).Error
}

func LoadPasswordEnvelopeKey(c *ctx.Context) (*secu.PasswordEnvelopeKey, error) {
	var state localAuthState
	// SQL traces on slow or failed statements must not contain private keys.
	db := DB(c).Session(&gorm.Session{Logger: logger.Default.LogMode(logger.Silent)})
	if err := db.First(&state, localAuthID).Error; err != nil {
		return nil, err
	}
	if state.EnvelopePEM == "" {
		private, _, err := secu.GenerateRsaKeyPair("")
		if err != nil {
			return nil, err
		}
		if err := db.Model(&localAuthState{}).Where("id = ? AND (envelope_pem = '' OR envelope_pem IS NULL)", localAuthID).
			UpdateColumn("envelope_pem", string(private)).Error; err != nil {
			return nil, err
		}
		if err := db.First(&state, localAuthID).Error; err != nil {
			return nil, err
		}
	}
	key, err := secu.ParsePasswordEnvelopeKey([]byte(state.EnvelopePEM))
	if err != nil {
		return nil, errors.New("failed to load the password envelope key")
	}
	return key, nil
}
