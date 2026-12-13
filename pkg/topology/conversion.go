package topology

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/ccfos/nightingale/v6/models"
	"github.com/google/uuid"
	"github.com/toolkits/pkg/logger"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

func (s *Store) Start(ctx context.Context) func() {
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(2 * time.Second)
		defer ticker.Stop()
		for ctx.Err() == nil {
			handled, err := s.processNext(ctx)
			if err != nil && ctx.Err() == nil {
				logger.Errorf("topology conversion queue: %v", err)
			}
			if handled && err == nil {
				continue
			}
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
	return func() { <-done }
}

func (s *Store) processNext(ctx context.Context) (bool, error) {
	now := time.Now()
	db := s.db.WithContext(ctx)
	available := db.Model(&models.TopologyVersion{}).
		Where("status = ? AND claim_until <= ? AND diagram_id IN (?)", Converting, now.UnixMilli(),
			db.Model(&models.TopologyDiagram{}).Select("id").Where("deleted = ?", false))
	var version models.TopologyVersion
	if err := available.Session(&gorm.Session{}).First(&version).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return false, nil
		}
		return false, err
	}
	token := uuid.NewString()
	result := available.Where("id = ?", version.ID).Updates(map[string]interface{}{
		"claim_token": token, "claim_until": now.Add(3 * time.Minute).UnixMilli(),
	})
	if result.Error != nil || result.RowsAffected == 0 {
		return false, result.Error
	}

	preview, err := s.convertFile(ctx, version)
	if ctx.Err() != nil {
		s.discard(preview)
		// This claim is already fenced if another node recovered it or a user supplied a preview.
		release, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		err = s.claim(s.db.WithContext(release), version.ID, token).Updates(map[string]interface{}{
			"claim_token": "", "claim_until": 0,
		}).Error
		return true, err
	}
	if err != nil {
		logger.Warningf("topology version %d conversion failed: %v", version.ID, err)
		return true, s.claim(db, version.ID, token).Updates(map[string]interface{}{
			"status": Failed, "claim_token": "", "claim_until": 0,
		}).Error
	}
	commitAttempted, err := s.publish(ctx, version, preview, "", token)
	if err != nil {
		if !commitAttempted {
			s.discard(preview)
		}
		if errors.Is(err, gorm.ErrRecordNotFound) || errors.Is(err, ErrConflict) {
			err = nil
		}
	}
	return true, err
}

func (s *Store) claim(db *gorm.DB, id int64, token string) *gorm.DB {
	return db.Model(&models.TopologyVersion{}).Where("id = ? AND status = ? AND claim_token = ? AND claim_until > ?", id, Converting, token, time.Now().UnixMilli())
}

func (s *Store) publish(ctx context.Context, version models.TopologyVersion, preview models.TopologyFile, by, token string) (bool, error) {
	return fileTransaction(s.db.WithContext(ctx), func(tx *gorm.DB) error {
		var diagram models.TopologyDiagram
		if err := active(tx, version.DiagramID).Clauses(clause.Locking{Strength: "UPDATE"}).Select("id").First(&diagram).Error; err != nil {
			return err
		}
		q := tx.Model(&models.TopologyVersion{}).Where("id = ? AND diagram_id = ? AND status <> ?", version.ID, version.DiagramID, Ready)
		if token != "" {
			q = s.claim(tx, version.ID, token)
		}
		if err := updateOne(q, map[string]interface{}{
			"preview_key": preview.Key, "preview_name": preview.Name, "preview_mime": preview.MIME, "preview_size": preview.Size,
			"preview_sha256": preview.SHA256, "preview_by": by, "status": Ready, "claim_token": "", "claim_until": 0,
		}); err != nil {
			return err
		}
		return active(tx, version.DiagramID).Where("current_sequence < ?", version.Sequence).Updates(map[string]interface{}{
			"current_sequence": version.Sequence, "current_version_id": version.ID,
		}).Error
	})
}

func (s *Store) convertFile(ctx context.Context, version models.TopologyVersion) (models.TopologyFile, error) {
	var empty models.TopologyFile
	source, err := s.filePath(version.Source)
	if err != nil {
		return empty, err
	}
	work, err := os.MkdirTemp(filepath.Join(s.files.Root, "temporary"), "visio-*")
	if err != nil {
		return empty, err
	}
	defer os.RemoveAll(work)
	input := filepath.Join(work, "drawing"+strings.ToLower(filepath.Ext(version.Source.Name)))
	// Link the immutable source on the same private filesystem to give Draw a safe name and extension.
	if err := os.Link(source, input); err != nil {
		return empty, err
	}
	outputDir := filepath.Join(work, "output")
	if err := os.Mkdir(outputDir, 0700); err != nil {
		return empty, err
	}
	if err := s.convert(ctx, input, outputDir); err != nil {
		return empty, err
	}
	output := filepath.Join(outputDir, "drawing.pdf")
	stat, err := os.Lstat(output)
	if err != nil || !stat.Mode().IsRegular() {
		return empty, errors.New("Draw did not produce a regular preview PDF")
	}
	file, err := os.Open(output)
	if err != nil {
		return empty, err
	}
	defer file.Close()
	return s.stage(Upload{Name: strings.TrimSuffix(version.Source.Name, filepath.Ext(version.Source.Name)) + ".pdf", Body: file}, true)
}

func (s *Store) convertVisio(parent context.Context, input, output string) error {
	bwrap, err := exec.LookPath("bwrap")
	if err != nil {
		return fmt.Errorf("find bubblewrap: %w", err)
	}
	office := s.office
	if office == "" {
		office = "soffice"
	}
	office, err = exec.LookPath(office)
	if err != nil {
		return fmt.Errorf("find LibreOffice Draw: %w", err)
	}
	office, err = filepath.EvalSymlinks(office)
	if err != nil {
		return fmt.Errorf("resolve LibreOffice Draw: %w", err)
	}
	if !strings.HasPrefix(office, "/usr/") || strings.HasPrefix(office, "/usr/local/") {
		return errors.New("LibreOffice Draw must be installed under the system /usr directory")
	}
	profile := filepath.Join(filepath.Dir(output), "registrymodifications.xcu")
	const settings = `<oor:items xmlns:oor="http://openoffice.org/2001/registry"><item oor:path="/org.openoffice.Office.Common/Security/Scripting"><prop oor:name="MacroSecurityLevel" oor:op="fuse"><value>3</value></prop></item></oor:items>`
	if err := os.WriteFile(profile, []byte(settings), 0600); err != nil {
		return err
	}
	result, err := os.OpenFile(filepath.Join(output, "drawing.pdf"), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(parent, 70*time.Second)
	defer cancel()
	sandboxInput := "/input/" + filepath.Base(input)
	// The sandbox has no writable host paths. Only the resulting PDF is streamed out.
	const script = `mkdir -p /tmp/lo/user /tmp/output
cp /profile.xcu /tmp/lo/user/registrymodifications.xcu
"$@" >&2
exec cat /tmp/output/drawing.pdf`
	args := []string{"--unshare-all", "--unshare-user", "--die-with-parent", "--new-session", "--disable-userns", "--clearenv",
		"--setenv", "HOME", "/tmp", "--setenv", "PATH", "/usr/bin:/bin", "--setenv", "LANG", "C.UTF-8",
		"--ro-bind", "/usr", "/usr", "--tmpfs", "/usr/local", "--ro-bind", "/bin", "/bin", "--ro-bind", "/lib", "/lib",
		"--ro-bind-try", "/lib64", "/lib64", "--ro-bind-try", "/etc/fonts", "/etc/fonts",
		"--ro-bind-try", "/etc/libreoffice", "/etc/libreoffice", "--proc", "/proc", "--dev", "/dev",
		"--size", "201326592", "--tmpfs", "/tmp", "--dir", "/input", "--ro-bind", input, sandboxInput,
		"--ro-bind", profile, "/profile.xcu", "--remount-ro", "/usr/local", "--remount-ro", "/dev", "--remount-ro", "/", "--chdir", "/tmp",
		"--", "/usr/bin/prlimit", "--fsize=52428800", "--as=3221225472", "--cpu=65",
		"--", "/bin/sh", "-ec", script, "topology-draw", office,
		"-env:UserInstallation=file:///tmp/lo", "--headless", "--nologo", "--nodefault", "--nolockcheck", "--norestore",
		"--infilter=Visio Document", "--convert-to", "pdf:draw_pdf_Export", "--outdir", "/tmp/output", sandboxInput}
	cmd := exec.CommandContext(ctx, bwrap, args...)
	cmd.Stdout = result
	runErr := cmd.Run()
	closeErr := result.Close()
	if runErr != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("isolated LibreOffice Draw: %w", runErr)
	}
	return closeErr
}
