package models

// TopologyDiagram points to the newest upload and the newest viewable version.
type TopologyDiagram struct {
	ID               int64  `json:"id" gorm:"primaryKey"`
	Title            string `json:"title" gorm:"size:255;not null"`
	Site             string `json:"site" gorm:"size:100;not null"`
	Category         string `json:"category" gorm:"size:32;not null"`
	Description      string `json:"description" gorm:"type:text;not null"`
	Revision         int64  `json:"revision" gorm:"not null"`
	LatestSequence   int64  `json:"-" gorm:"not null"`
	LatestVersionID  int64  `json:"latest_version_id" gorm:"not null"`
	CurrentSequence  int64  `json:"-" gorm:"not null"`
	CurrentVersionID int64  `json:"current_version_id" gorm:"not null"`
	UpdatedAt        int64  `json:"updated_at" gorm:"autoUpdateTime:false;not null;index:idx_topology_diagram_listing,priority:2"`
	UpdatedBy        string `json:"updated_by" gorm:"size:255;not null"`
	Deleted          bool   `json:"-" gorm:"not null;index:idx_topology_diagram_listing,priority:1"`
	LatestStatus     string `json:"latest_status" gorm:"-"`
}

func (TopologyDiagram) TableName() string { return "topology_diagram" }

type TopologyFile struct {
	Key    string `json:"-" gorm:"size:36;not null"`
	Name   string `json:"name" gorm:"size:255;not null"`
	MIME   string `json:"mime" gorm:"size:80;not null"`
	Size   int64  `json:"size" gorm:"not null"`
	SHA256 string `json:"sha256" gorm:"size:64;not null"`
}

type TopologyVersion struct {
	ID         int64        `json:"id" gorm:"primaryKey"`
	DiagramID  int64        `json:"diagram_id" gorm:"not null;uniqueIndex:idx_topology_diagram_sequence,priority:1"`
	Sequence   int64        `json:"sequence" gorm:"not null;uniqueIndex:idx_topology_diagram_sequence,priority:2"`
	Source     TopologyFile `json:"source" gorm:"embedded;embeddedPrefix:source_"`
	Preview    TopologyFile `json:"preview" gorm:"embedded;embeddedPrefix:preview_"`
	Status     string       `json:"status" gorm:"size:24;not null;index:idx_topology_conversion,priority:1"`
	ClaimToken string       `json:"-" gorm:"size:36;not null"`
	ClaimUntil int64        `json:"-" gorm:"not null;index:idx_topology_conversion,priority:2"`
	CreatedAt  int64        `json:"created_at" gorm:"autoCreateTime:false;not null"`
	CreatedBy  string       `json:"created_by" gorm:"size:255;not null"`
	PreviewBy  string       `json:"preview_by" gorm:"size:255;not null"`
}

func (TopologyVersion) TableName() string { return "topology_version" }
