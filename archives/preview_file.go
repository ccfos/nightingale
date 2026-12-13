package archives

import (
	"os"
	"path/filepath"
	"strings"
)

// ValidatePreviewFile validates a read-only PDF or image stored in a temporary file.
func (s *Service) ValidatePreviewFile(file *os.File, name string) (string, error) {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".pdf", ".png", ".jpg", ".jpeg":
	default:
		return "", invalid("Only PDF, PNG and JPEG are supported")
	}
	kind, mime, err := validateFile(file, name, false)
	if err == nil && kind == "pdf" {
		_, err = s.inspectPDF(file.Name(), "")
	}
	return mime, err
}
