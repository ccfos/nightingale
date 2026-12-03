package router

import (
	"errors"
	"strings"

	"github.com/ccfos/nightingale/v6/models"
	"github.com/ccfos/nightingale/v6/pkg/ctx"
	"github.com/ccfos/nightingale/v6/pkg/httpx"
)

// InitCenterAuthSigningKeys preserves the OSS center's historical precedence.
// Existing file keys only take effect after the operator explicitly enables one.
func InitCenterAuthSigningKeys(c *ctx.Context, http *httpx.Config) error {
	if !http.JWTAuth.UseConfiguredSigningKey {
		http.JWTAuth.SigningKey = ""
	} else if strings.TrimSpace(http.JWTAuth.SigningKey) == "" {
		return errors.New("HTTP.JWTAuth.UseConfiguredSigningKey requires SigningKey")
	}
	return InitAuthSigningKeys(c, http)
}

func InitAuthSigningKeys(c *ctx.Context, http *httpx.Config) error {
	needMCP := http.MCPAuth.Enable && strings.TrimSpace(http.MCPAuth.SigningKey) == ""
	session, mcp, err := models.LoadAuthSigningKeys(c, http.JWTAuth.SigningKey == "", needMCP)
	if err != nil {
		return err
	}
	if http.JWTAuth.SigningKey == "" {
		http.JWTAuth.SigningKey = session
	}
	if needMCP {
		http.MCPAuth.GeneratedSigningKey = mcp
	}
	if http.MCPAuth.Enable && http.MCPAuth.OAuthSigningKey() == http.JWTAuth.SigningKey {
		return errors.New("MCP and session JWT signing keys must be different")
	}
	return nil
}
