package models

import (
	"errors"
	"fmt"

	"github.com/ccfos/nightingale/v6/pkg/ctx"
	"github.com/ccfos/nightingale/v6/pkg/secu"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/logger"
)

const localAuthID = 1

// This singleton is also the transaction lock shared by policy and credential
// writers. Its private key is outside the generic configs API.
type localAuthState struct {
	ID          int    `gorm:"primaryKey;autoIncrement:false"`
	EnvelopePEM string `gorm:"type:text"`
}

func InitLocalAuth(c *ctx.Context) error {
	db := DB(c)
	if !db.Migrator().HasTable(&localAuthState{}) {
		schema := db
		if db.Dialector.Name() == "mysql" {
			schema = db.Set("gorm:table_options", "ENGINE=InnoDB")
		}
		if err := schema.Migrator().CreateTable(&localAuthState{}); err != nil && !db.Migrator().HasTable(&localAuthState{}) {
			return err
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

	return localAuthTransaction(c, func(tx *ctx.Context) error {
		var rows []Configs
		db := DB(tx)
		if err := builtinConfigByKey(db.Model(&Configs{}), PasswordPolicyConfigKey).
			Order("CASE WHEN password_policy_slot IS NULL THEN 1 ELSE 0 END, id").
			Find(&rows).Error; err != nil {
			return err
		}

		var keep int64
		for _, row := range rows {
			if keep == 0 {
				if _, err := parsePasswordPolicy(row.Cval); err == nil {
					keep = row.Id
					continue
				}
			}
			// Keep the original value available to operators inspecting legacy data.
			key := fmt.Sprintf("legacy_password_policy_%d", row.Id)
			if err := db.Model(&Configs{}).Where("id = ?", row.Id).
				UpdateColumns(map[string]interface{}{"ckey": key, "password_policy_slot": nil}).Error; err != nil {
				return err
			}
		}
		if keep == 0 {
			return nil // No explicit policy. The built-in defaults apply.
		}
		return db.Model(&Configs{}).Where("id = ?", keep).UpdateColumn("password_policy_slot", localAuthID).Error
	})
}

func localAuthTransaction(c *ctx.Context, run func(*ctx.Context) error) error {
	return DB(c).Transaction(func(tx *gorm.DB) error {
		// A write locks this row on server databases and acquires the write
		// transaction before any read on SQLite.
		if err := tx.Model(&localAuthState{}).Where("id = ?", localAuthID).
			UpdateColumn("id", gorm.Expr("id")).Error; err != nil {
			return err
		}
		next := *c
		next.DB = tx
		return run(&next)
	})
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
