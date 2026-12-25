// Package agentassets holds the build-time-pinned collector metadata and the
// install-script template, embedded into the binary so they stay correct even
// in deployments where the on-disk agents/ directory was stripped.
package agentassets

import (
	_ "embed"
	"strings"
)

// scripts/download_categraf.sh reads the same default tag at release time.
// Center.CategrafVersion overrides it at runtime for operator-managed packages.
//
//go:embed categraf.version
var categrafVersionRaw string

// InstallCategrafTpl is the install script served by
// GET /api/n9e/agents/categraf/install.sh. It is a text/template (NOT
// html/template — HTML escaping would corrupt shell syntax).
//
//go:embed install-categraf.sh.tmpl
var InstallCategrafTpl string

// CollectConfigScript is served by GET /api/n9e/agents/categraf/collect.sh.
// It is a plain file, not a template: the plugin config it applies travels
// base64-encoded on the command line, so nothing needs to be rendered in.
//
//go:embed collect-config.sh
var CollectConfigScript string

// CategrafVersion returns the pinned categraf release tag, e.g. "v0.5.15".
func CategrafVersion() string {
	return strings.TrimSpace(categrafVersionRaw)
}
