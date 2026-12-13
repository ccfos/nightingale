package topology

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/ccfos/nightingale/v6/archives"
	"github.com/ccfos/nightingale/v6/models"
	"github.com/google/uuid"
)

const MaxFileBytes = archives.MaxFileBytes

type Upload struct {
	Name string
	Body io.Reader
}

func (s *Store) stage(upload Upload, preview bool) (models.TopologyFile, error) {
	result := models.TopologyFile{}
	name := path.Base(strings.ReplaceAll(strings.TrimSpace(upload.Name), "\\", "/"))
	if name == "." || name == "/" || !utf8.ValidString(name) || utf8.RuneCountInString(name) > 255 || strings.ContainsFunc(name, unicode.IsControl) {
		return result, ErrFile
	}
	if err := s.files.Prepare(); err != nil {
		return result, err
	}
	f, err := os.CreateTemp(filepath.Join(s.files.Root, "temporary"), "upload-*")
	if err != nil {
		return result, err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	hash := sha256.New()
	size, err := io.Copy(io.MultiWriter(f, hash), io.LimitReader(upload.Body, MaxFileBytes+1))
	if err != nil {
		return result, err
	}
	if size == 0 || size > MaxFileBytes {
		return result, ErrFile
	}
	mime, err := s.validateFile(f, name, size, preview)
	if err != nil {
		return result, err
	}
	if err := f.Sync(); err != nil {
		return result, err
	}
	if err := f.Close(); err != nil {
		return result, err
	}
	result = models.TopologyFile{Key: uuid.NewString(), Name: name, MIME: mime, Size: size, SHA256: hex.EncodeToString(hash.Sum(nil))}
	destination, err := s.filePath(result)
	if err != nil {
		return result, err
	}
	return result, os.Rename(f.Name(), destination)
}

func (s *Store) validateFile(f *os.File, name string, size int64, preview bool) (string, error) {
	ext := strings.ToLower(filepath.Ext(name))
	switch {
	case ext == ".pdf" || ext == ".png" || ext == ".jpg" || ext == ".jpeg":
		return s.files.ValidatePreviewFile(f, name)
	case preview:
		return "", ErrFile
	case ext == ".vsd":
		signature := make([]byte, 8)
		if _, err := f.ReadAt(signature, 0); err != nil || !bytes.Equal(signature, []byte{0xd0, 0xcf, 0x11, 0xe0, 0xa1, 0xb1, 0x1a, 0xe1}) {
			return "", ErrFile
		}
		return "application/vnd.visio", nil
	case ext == ".vsdx":
		if err := validateVSDX(f, size); err != nil {
			return "", err
		}
		return "application/vnd.ms-visio.drawing", nil
	case ext == ".eddx":
		// The opaque source is only ever served as an attachment.
		return "application/octet-stream", nil
	default:
		return "", ErrFile
	}
}

func validateVSDX(file *os.File, size int64) error {
	z, err := zip.NewReader(file, size)
	if err != nil || len(z.File) > 4096 {
		return ErrFile
	}
	const expandedLimit = 256 << 20
	var expanded uint64
	members := make(map[string]bool, len(z.File))
	for _, entry := range z.File {
		name := strings.TrimSuffix(entry.Name, "/")
		if name == "." || name == ".." || strings.HasPrefix(name, "../") || path.IsAbs(name) || path.Clean(name) != name || strings.Contains(name, "\\") ||
			entry.Mode()&os.ModeSymlink != 0 || entry.Flags&1 != 0 || members[name] || entry.UncompressedSize64 > expandedLimit-expanded ||
			strings.HasSuffix(strings.ToLower(name), "/vbaproject.bin") {
			return ErrFile
		}
		expanded += entry.UncompressedSize64
		members[name] = true
	}
	if !members["[Content_Types].xml"] || !members["visio/document.xml"] || !members["visio/pages/pages.xml"] {
		return ErrFile
	}
	return nil
}

func (s *Store) filePath(file models.TopologyFile) (string, error) {
	if _, err := uuid.Parse(file.Key); err != nil {
		return "", errors.New("invalid topology object identifier")
	}
	return filepath.Join(s.files.Root, "objects", file.Key), nil
}

func (s *Store) discard(file models.TopologyFile) {
	if name, err := s.filePath(file); err == nil {
		_ = os.Remove(name)
	}
}

func (s *Store) Open(file models.TopologyFile) (*os.File, error) {
	name, err := s.filePath(file)
	if err != nil {
		return nil, err
	}
	return os.Open(name)
}
