// Package sitevpn defines the private control socket used by the station VPN connector.
package sitevpn

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"regexp"
	"time"
)

const SocketEnv = "N9E_SITE_VPN_SOCKET"

const MaxPairBody = 4096

var enrollmentCodePattern = regexp.MustCompile("^[A-Za-z0-9_-]{32,128}(\\.[A-Za-z0-9_-]+)?$")

func ValidEnrollmentCode(code string) bool {
	return len(code) <= 2048 && enrollmentCodePattern.MatchString(code)
}

type Status struct {
	Configured    bool   `json:"configured"`
	Enabled       bool   `json:"enabled"`
	State         string `json:"state"`
	Server        string `json:"server,omitempty"`
	Protocol      string `json:"protocol,omitempty"`
	SiteID        string `json:"siteId,omitempty"`
	SiteName      string `json:"siteName,omitempty"`
	CustomerName  string `json:"customerName,omitempty"`
	TunnelAddress string `json:"tunnelAddress,omitempty"`
	ExpiresAt     string `json:"expiresAt,omitempty"`
	Problem       string `json:"problem,omitempty"`
}

type EnableRequest struct {
	Enabled *bool `json:"enabled"`
}

func SetEnabled(ctx context.Context, socket string, enabled bool) (Status, error) {
	data, _ := json.Marshal(EnableRequest{Enabled: &enabled})
	return call(ctx, socket, http.MethodPut, "/enabled", bytes.NewReader(data))
}

type PairRequest struct {
	Code string `json:"code"`
}

type Reply struct {
	Status Status `json:"status"`
	Error  string `json:"error,omitempty"`
}

func Call(ctx context.Context, socket string, pair *PairRequest) (Status, error) {
	if pair == nil {
		return call(ctx, socket, http.MethodGet, "/status", nil)
	}
	data, err := json.Marshal(pair)
	if err != nil {
		return Status{}, err
	}
	return call(ctx, socket, http.MethodPost, "/pair", bytes.NewReader(data))
}

func Test(ctx context.Context, socket string) (Status, error) {
	return call(ctx, socket, http.MethodPost, "/test", nil)
}

func Delete(ctx context.Context, socket string) (Status, error) {
	return call(ctx, socket, http.MethodDelete, "/connection", nil)
}

func call(ctx context.Context, socket, method, path string, body io.Reader) (Status, error) {
	tr := &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", socket)
		},
	}
	defer tr.CloseIdleConnections()
	client := &http.Client{
		Transport:     tr,
		Timeout:       15 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	req, err := http.NewRequestWithContext(ctx, method, "http://connector"+path, body)
	if err != nil {
		return Status{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := client.Do(req)
	if err != nil {
		return Status{}, errors.New("connector_unavailable")
	}
	defer res.Body.Close()
	var reply Reply
	if err := json.NewDecoder(io.LimitReader(res.Body, 4096)).Decode(&reply); err != nil {
		return Status{}, errors.New("connector_unavailable")
	}
	if res.StatusCode != http.StatusOK {
		switch reply.Error {
		case "invalid_code", "enrollment_rejected", "gva_unavailable", "site_mismatch", "storage_error", "operation_pending", "connector_disabled":
			return reply.Status, errors.New(reply.Error)
		default:
			return reply.Status, errors.New("connector_unavailable")
		}
	}
	return reply.Status, nil
}
