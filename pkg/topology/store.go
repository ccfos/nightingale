package topology

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/ccfos/nightingale/v6/archives"
	"github.com/ccfos/nightingale/v6/models"
	"gorm.io/gorm"
)

const (
	PermissionView   = "/targets/topology"
	PermissionManage = "/targets/topology/manage"

	Ready      = "ready"
	Converting = "converting"
	NeedsFile  = "needs_preview"
	Failed     = "failed"
)

var (
	ErrMetadata = errors.New("Invalid topology title, site or category")
	ErrFile     = errors.New("Invalid topology file type, content or size")
	ErrConflict = errors.New("Topology has changed; reload and try again")
	ErrPreview  = errors.New("This version has no online preview")
)

type Store struct {
	db      *gorm.DB
	files   *archives.Service
	office  string
	convert func(context.Context, string, string) error
}

func New(db *gorm.DB, root, node, office string) *Store {
	if root == "" {
		root = filepath.Join("data", "topology")
	}
	store := &Store{db: db, files: archives.New(db, root), office: office}
	store.files.ConfigureExports(node, "", 30)
	store.convert = store.convertVisio
	return store
}

type Metadata struct {
	Title       string `json:"title"`
	Site        string `json:"site"`
	Category    string `json:"category"`
	Description string `json:"description"`
}

func (m *Metadata) validate() error {
	m.Title = strings.TrimSpace(m.Title)
	m.Site = strings.TrimSpace(m.Site)
	m.Description = strings.TrimSpace(m.Description)
	if m.Title == "" || utf8.RuneCountInString(m.Title) > 255 || utf8.RuneCountInString(m.Site) > 100 || utf8.RuneCountInString(m.Description) > 2000 {
		return ErrMetadata
	}
	switch m.Category {
	case "network", "server", "logical", "other":
		return nil
	}
	return ErrMetadata
}

type ListQuery struct {
	Keyword, Site, Category string
	Page, Limit             int
}

type Detail struct {
	models.TopologyDiagram
	Current  *models.TopologyVersion  `json:"current"`
	Versions []models.TopologyVersion `json:"versions"`
	Total    int64                    `json:"total"`
}

func (s *Store) List(ctx context.Context, query ListQuery) ([]models.TopologyDiagram, int64, error) {
	db := s.db.WithContext(ctx)
	q := db.Model(&models.TopologyDiagram{}).Where("deleted = ?", false)
	if keyword := strings.TrimSpace(query.Keyword); keyword != "" {
		keyword = strings.NewReplacer("!", "!!", "%", "!%", "_", "!_").Replace(strings.ToLower(keyword))
		q = q.Where("LOWER(title) LIKE ? ESCAPE '!'", "%"+keyword+"%")
	}
	if query.Site != "" {
		q = q.Where("site = ?", query.Site)
	}
	if query.Category != "" {
		q = q.Where("category = ?", query.Category)
	}
	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	page, limit := pagination(query.Page, query.Limit)
	rows := make([]models.TopologyDiagram, 0)
	if err := q.Order("updated_at DESC, id DESC").Offset((page - 1) * limit).Limit(limit).Find(&rows).Error; err != nil {
		return nil, 0, err
	}
	latest := make(map[int64]string, len(rows))
	if len(rows) > 0 {
		ids := make([]int64, 0, len(rows))
		for _, row := range rows {
			ids = append(ids, row.LatestVersionID)
		}
		var versions []models.TopologyVersion
		if err := db.Select("id", "status").Where("id IN ?", ids).Find(&versions).Error; err != nil {
			return nil, 0, err
		}
		for _, version := range versions {
			latest[version.ID] = version.Status
		}
		for i := range rows {
			rows[i].LatestStatus = latest[rows[i].LatestVersionID]
		}
	}
	return rows, total, nil
}

func (s *Store) Get(ctx context.Context, id int64, page int) (Detail, error) {
	var result Detail
	db := s.db.WithContext(ctx)
	if err := active(db, id).First(&result.TopologyDiagram).Error; err != nil {
		return result, err
	}
	var latest models.TopologyVersion
	if err := db.Select("status").First(&latest, result.LatestVersionID).Error; err != nil {
		return result, err
	}
	result.LatestStatus = latest.Status
	if result.CurrentVersionID != 0 {
		var current models.TopologyVersion
		if err := db.Where("diagram_id = ?", id).First(&current, result.CurrentVersionID).Error; err != nil {
			return result, err
		}
		result.Current = &current
	}
	result.Versions = make([]models.TopologyVersion, 0)
	versions := db.Model(&models.TopologyVersion{}).Where("diagram_id = ?", id)
	if err := versions.Count(&result.Total).Error; err != nil {
		return result, err
	}
	page, limit := pagination(page, 20)
	err := versions.Order("sequence DESC").Offset((page - 1) * limit).Limit(limit).Find(&result.Versions).Error
	return result, err
}

func pagination(page, limit int) (int, int) {
	if limit < 1 || limit > 100 {
		limit = 20
	}
	return min(max(page, 1), 1_000_000), limit
}

func active(db *gorm.DB, id int64) *gorm.DB {
	return db.Model(&models.TopologyDiagram{}).Where("id = ? AND deleted = ?", id, false)
}

// Keep staged files if the database may have accepted a commit whose response was lost.
func fileTransaction(db *gorm.DB, update func(*gorm.DB) error) (commitAttempted bool, err error) {
	err = db.Transaction(func(tx *gorm.DB) error {
		updateErr := update(tx)
		commitAttempted = updateErr == nil
		return updateErr
	})
	return
}

func updateOne(q *gorm.DB, fields map[string]interface{}) error {
	result := q.Updates(fields)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return ErrConflict
	}
	return nil
}

func (s *Store) Update(ctx context.Context, id, revision int64, by string, metadata Metadata) error {
	if err := metadata.validate(); err != nil {
		return err
	}
	return updateOne(active(s.db.WithContext(ctx), id).Where("revision = ?", revision), map[string]interface{}{
		"title": metadata.Title, "site": metadata.Site, "category": metadata.Category, "description": metadata.Description,
		"revision": revision + 1, "updated_by": by, "updated_at": time.Now().UnixMilli(),
	})
}

func (s *Store) Delete(ctx context.Context, id, revision int64, by string) error {
	return updateOne(active(s.db.WithContext(ctx), id).Where("revision = ?", revision), map[string]interface{}{
		"deleted": true, "revision": revision + 1, "updated_by": by, "updated_at": time.Now().UnixMilli(),
	})
}

// AddVersion creates a diagram on the first upload and otherwise checks the last read revision.
func (s *Store) AddVersion(ctx context.Context, id, revision int64, by string, metadata Metadata, original Upload, preview *Upload) (models.TopologyVersion, error) {
	version := models.TopologyVersion{CreatedBy: by, CreatedAt: time.Now().UnixMilli()}
	db := s.db.WithContext(ctx)
	var diagram models.TopologyDiagram
	if id == 0 {
		if err := metadata.validate(); err != nil {
			return version, err
		}
		diagram = models.TopologyDiagram{Title: metadata.Title, Site: metadata.Site, Category: metadata.Category, Description: metadata.Description, UpdatedBy: by, UpdatedAt: version.CreatedAt}
	} else {
		if err := active(db, id).First(&diagram).Error; err != nil {
			return version, err
		}
		if diagram.Revision != revision {
			return version, ErrConflict
		}
	}

	source, err := s.stage(original, false)
	if err != nil {
		return version, err
	}
	version.Source = source
	version.Status = Ready
	if preview != nil {
		version.Preview, err = s.stage(*preview, true)
		if err != nil {
			s.discard(source)
			return version, err
		}
		version.PreviewBy = by
	} else {
		switch strings.ToLower(filepath.Ext(source.Name)) {
		case ".vsd", ".vsdx":
			version.Status = Converting
		case ".eddx":
			version.Status = NeedsFile
		default:
			version.Preview, version.PreviewBy = source, by
		}
	}

	commitAttempted, err := fileTransaction(db, func(tx *gorm.DB) error {
		if id == 0 {
			if err := tx.Create(&diagram).Error; err != nil {
				return err
			}
		}
		version.DiagramID, version.Sequence = diagram.ID, diagram.LatestSequence+1
		// Reserve the sequence before inserting the version so concurrent uploads see a revision conflict.
		if err := updateOne(active(tx, diagram.ID).Where("revision = ?", revision), map[string]interface{}{
			"latest_sequence": version.Sequence, "revision": revision + 1, "updated_at": version.CreatedAt, "updated_by": by,
		}); err != nil {
			return err
		}
		if err := tx.Create(&version).Error; err != nil {
			return err
		}
		fields := map[string]interface{}{"latest_version_id": version.ID}
		if version.Status == Ready {
			fields["current_version_id"] = version.ID
			fields["current_sequence"] = version.Sequence
		}
		return active(tx, diagram.ID).Updates(fields).Error
	})
	if err != nil && !commitAttempted {
		s.discard(version.Source)
		if version.Preview.Key != version.Source.Key {
			s.discard(version.Preview)
		}
	}
	return version, err
}

func (s *Store) Version(ctx context.Context, id, versionID int64) (models.TopologyVersion, error) {
	var version models.TopologyVersion
	db := s.db.WithContext(ctx)
	err := db.Where("id = ? AND diagram_id = ? AND EXISTS (?)", versionID, id, active(db, id).Select("1")).First(&version).Error
	return version, err
}

func (s *Store) SetPreview(ctx context.Context, id, versionID int64, by string, upload Upload) error {
	version, err := s.Version(ctx, id, versionID)
	if err != nil {
		return err
	}
	if version.Status == Ready {
		return ErrConflict
	}
	preview, err := s.stage(upload, true)
	if err != nil {
		return err
	}
	commitAttempted, err := s.publish(ctx, version, preview, by, "")
	if err != nil && !commitAttempted {
		s.discard(preview)
	}
	return err
}

func (s *Store) Retry(ctx context.Context, id, versionID int64) error {
	db := s.db.WithContext(ctx)
	result := db.Model(&models.TopologyVersion{}).
		Where("id = ? AND diagram_id = ? AND status = ? AND EXISTS (?)", versionID, id, Failed, active(db, id).Select("1")).
		Update("status", Converting)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return ErrConflict
	}
	return nil
}
