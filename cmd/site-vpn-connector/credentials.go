package main

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

const (
	privateKeyName = "client-key.pem"
	credentialName = "credentials.json"
	profileName    = "client.conf"
)

type credential struct {
	SiteID         string    `json:"siteId"`
	SiteName       string    `json:"siteName,omitempty"`
	CustomerName   string    `json:"customerName,omitempty"`
	RemoteHost     string    `json:"remoteHost"`
	RemotePort     int       `json:"remotePort"`
	Protocol       string    `json:"protocol"`
	ServerName     string    `json:"serverName"`
	TunnelAddress  string    `json:"tunnelAddress"`
	CAPEM          string    `json:"caPem"`
	CertificatePEM string    `json:"certificatePem"`
	ExpiresAt      time.Time `json:"expiresAt"`
	RenewalToken   string    `json:"renewalToken"`
	TLSCryptKey    string    `json:"tlsCryptKey"`
}

var (
	siteNamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$`)
	dnsNamePattern  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.-]{0,252}$`)
	tokenPattern    = regexp.MustCompile(`^[A-Za-z0-9_-]{32,128}$`)
	tlsCryptPattern = regexp.MustCompile(`(?m)^-----BEGIN OpenVPN Static key V1-----\r?\n(?:[A-Fa-f0-9]{32}\r?\n){16}-----END OpenVPN Static key V1-----\r?$`)
)

func readOrCreateKey(directory string) (*ecdsa.PrivateKey, error) {
	file := filepath.Join(directory, privateKeyName)
	data, err := os.ReadFile(file)
	if err == nil {
		block, rest := pem.Decode(data)
		if block == nil || block.Type != "EC PRIVATE KEY" || len(bytes.TrimSpace(rest)) != 0 {
			return nil, errors.New("invalid stored key")
		}
		key, err := x509.ParseECPrivateKey(block.Bytes)
		if err != nil || key.Curve != elliptic.P256() {
			return nil, errors.New("invalid stored key")
		}
		return key, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	der, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return nil, err
	}
	data = pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: der})
	return key, writePrivate(directory, privateKeyName, data)
}

func writePrivate(directory, name string, data []byte) error {
	f, err := os.CreateTemp(directory, "."+name+"-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(data); err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	if err := os.Rename(f.Name(), filepath.Join(directory, name)); err != nil {
		return err
	}
	return syncDirectory(directory)
}

func syncDirectory(directory string) error {
	dir, err := os.Open(directory)
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}

func certificate(raw string) (*x509.Certificate, error) {
	block, rest := pem.Decode([]byte(raw))
	if block == nil || block.Type != "CERTIFICATE" || len(bytes.TrimSpace(rest)) != 0 ||
		!bytes.Equal(bytes.TrimSpace([]byte(raw)), bytes.TrimSpace(pem.EncodeToMemory(block))) {
		return nil, errors.New("invalid certificate PEM")
	}
	return x509.ParseCertificate(block.Bytes)
}

func safeHost(value string) bool {
	if ip, err := netip.ParseAddr(value); err == nil {
		return ip.Zone() == ""
	}
	if !dnsNamePattern.MatchString(value) {
		return false
	}
	for label := range strings.SplitSeq(value, ".") {
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
	}
	return true
}

func (value credential) validate(key *ecdsa.PrivateKey, now time.Time, requireUnexpired bool) error {
	tunnel, err := netip.ParseAddr(value.TunnelAddress)
	if err != nil || !tunnel.Is4() || !tunnel.IsPrivate() || tunnel.String() != value.TunnelAddress ||
		!siteNamePattern.MatchString(value.SiteID) ||
		!safeHost(value.RemoteHost) || !dnsNamePattern.MatchString(value.ServerName) ||
		value.RemotePort < 1 || value.RemotePort > 65535 ||
		(value.Protocol != "udp" && value.Protocol != "tcp") || !tokenPattern.MatchString(value.RenewalToken) {
		return errors.New("invalid VPN connection parameters")
	}
	if value.TLSCryptKey != "" && len(tlsCryptPattern.FindAllString(value.TLSCryptKey, 2)) != 1 {
		return errors.New("invalid tls-crypt material")
	}
	ca, err := certificate(value.CAPEM)
	if err != nil || !ca.IsCA {
		return errors.New("invalid VPN certificate authority")
	}
	leaf, err := certificate(value.CertificatePEM)
	if err != nil || leaf.IsCA || leaf.Subject.CommonName != value.SiteID || !leaf.NotAfter.Equal(value.ExpiresAt) ||
		len(leaf.ExtKeyUsage) != 1 || leaf.ExtKeyUsage[0] != x509.ExtKeyUsageClientAuth ||
		!key.PublicKey.Equal(leaf.PublicKey) {
		return errors.New("VPN certificate does not match the site key")
	}
	roots := x509.NewCertPool()
	roots.AddCert(ca)
	verifiedAt := now
	if !requireUnexpired && !now.Before(leaf.NotAfter) {
		verifiedAt = leaf.NotAfter.Add(-time.Second)
	}
	_, err = leaf.Verify(x509.VerifyOptions{
		Roots: roots, CurrentTime: verifiedAt, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
	})
	if err != nil || requireUnexpired && !now.Before(value.ExpiresAt) {
		return errors.New("invalid or expired VPN certificate")
	}
	return nil
}

func vpnProfile(value credential, key *ecdsa.PrivateKey) ([]byte, error) {
	der, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return nil, err
	}
	var result bytes.Buffer
	protocol := value.Protocol
	if protocol == "tcp" {
		protocol = "tcp-client"
	}
	fmt.Fprintf(&result, "client\ndev %s\ndev-type tun\nproto %s\nremote %s %d\nnobind\n",
		tunnelDevice, protocol, value.RemoteHost, value.RemotePort)
	fmt.Fprintf(&result, "remote-cert-tls server\nverify-x509-name %s name\n", value.ServerName)
	result.WriteString("tls-version-min 1.2\nroute-nopull\nscript-security 1\npersist-key\npersist-tun\nverb 2\n")
	fmt.Fprintf(&result, "<ca>\n%s\n</ca>\n<cert>\n%s\n</cert>\n<key>\n%s</key>\n",
		strings.TrimSpace(value.CAPEM), strings.TrimSpace(value.CertificatePEM),
		pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: der}))
	if value.TLSCryptKey != "" {
		fmt.Fprintf(&result, "<tls-crypt>\n%s\n</tls-crypt>\n", strings.TrimSpace(tlsCryptPattern.FindString(value.TLSCryptKey)))
	}
	return result.Bytes(), nil
}

func (c *connector) requestCredential(ctx context.Context, action, secret string, key *ecdsa.PrivateKey) (credential, string) {
	var result credential
	csr, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{Subject: pkix.Name{CommonName: "site-vpn"}}, key)
	if err != nil {
		return result, "storage_error"
	}
	fields := map[string]string{"csrPem": string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: csr}))}
	if action == "enroll" {
		fields["code"] = secret
	} else {
		fields["renewalToken"] = secret
	}
	body, err := json.Marshal(fields)
	if err != nil {
		return result, "storage_error"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.origin+"/api/site-vpn/"+action, bytes.NewReader(body))
	if err != nil {
		return result, "gva_unavailable"
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return result, "gva_unavailable"
	}
	defer resp.Body.Close()
	if resp.StatusCode >= http.StatusInternalServerError {
		return result, "gva_unavailable"
	}
	if resp.StatusCode != http.StatusOK {
		return result, "enrollment_rejected"
	}
	var envelope struct {
		Code *int       `json:"code"`
		Data credential `json:"data"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 32768)).Decode(&envelope); err != nil || envelope.Code == nil {
		return result, "gva_unavailable"
	}
	if *envelope.Code != 0 {
		return result, "enrollment_rejected"
	}
	return envelope.Data, ""
}
