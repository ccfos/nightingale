package models

import (
	"gorm.io/gorm"
	"gorm.io/gorm/schema"
)

type SiteAccessPayload string

func (SiteAccessPayload) GormDataType() string { return "text" }
func (SiteAccessPayload) GormDBDataType(db *gorm.DB, _ *schema.Field) string {
	if db.Dialector.Name() == "mysql" {
		return "longtext"
	}
	return "text"
}

// SiteAccessProjection holds the last confirmed control-plane snapshot for a site.
type SiteAccessProjection struct {
	SiteID      string            `gorm:"primaryKey;size:64"`
	Version     uint64            `gorm:"not null"`
	Payload     SiteAccessPayload `gorm:"not null"`
	ConfirmedAt int64             `gorm:"not null"`
}

func (SiteAccessProjection) TableName() string { return "site_access_projection" }

// SiteAccessUser identifies users managed through a site's approved roster.
type SiteAccessUser struct {
	PersonID  string `gorm:"primaryKey;size:64"`
	Issuer    string `gorm:"size:255;not null"`
	Subject   string `gorm:"size:191;not null"`
	LocalID   int64  `gorm:"not null;uniqueIndex:idx_site_access_user_local"`
	GroupID   int64  `gorm:"not null;default:0"`
	Generated bool   `gorm:"not null;default:false"`
}

func (SiteAccessUser) TableName() string { return "site_access_user" }

type SiteAccessAudit struct {
	ID        int64  `gorm:"primaryKey"`
	PersonID  string `gorm:"size:64;not null"`
	SiteID    string `gorm:"size:64;not null"`
	TargetID  int64  `gorm:"not null"`
	RequestID string `gorm:"size:96;not null"`
	Before    string `gorm:"size:64;not null"`
	After     string `gorm:"size:64;not null"`
	CreatedAt int64  `gorm:"not null"`
}

func (SiteAccessAudit) TableName() string { return "site_access_audit" }

// SiteAccessEvent keeps an authorized native candidate list until the control
// plane accepts it or the alert's delivery window closes.
type SiteAccessEvent struct {
	Key       string            `gorm:"primaryKey;size:64"`
	AlertID   int64             `gorm:"not null"`
	RuleID    int64             `gorm:"not null"`
	People    SiteAccessPayload `gorm:"not null"`
	ExpiresAt int64             `gorm:"not null;index:idx_site_access_event_expiry"`
	NextAt    int64             `gorm:"not null;index:idx_site_access_event_next"`
	Attempts  int               `gorm:"not null;default:0"`
}

func (SiteAccessEvent) TableName() string { return "site_access_event" }
