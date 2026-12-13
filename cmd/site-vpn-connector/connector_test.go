package main

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ccfos/nightingale/v6/pkg/sitevpn"
)

const testToken = "test-enrollment-code_00000000000000000"

func issueTestCredential(t *testing.T, siteID string, request string, expiry time.Time) credential {
	t.Helper()
	block, _ := pem.Decode([]byte(request))
	if block == nil {
		t.Fatal("missing CSR")
	}
	csr, err := x509.ParseCertificateRequest(block.Bytes)
	if err != nil || csr.CheckSignature() != nil {
		t.Fatal("invalid CSR")
	}
	caKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().Round(time.Second)
	ca := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "test VPN CA"}, NotBefore: now.Add(-time.Hour),
		NotAfter: now.Add(180 * 24 * time.Hour), IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign}
	caDER, err := x509.CreateCertificate(rand.Reader, ca, ca, caKey.Public(), caKey)
	if err != nil {
		t.Fatal(err)
	}
	leaf := &x509.Certificate{SerialNumber: big.NewInt(2), Subject: pkix.Name{CommonName: siteID}, NotBefore: now.Add(-time.Minute),
		NotAfter: expiry, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}
	leafDER, err := x509.CreateCertificate(rand.Reader, leaf, ca, csr.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	return credential{SiteID: siteID, RemoteHost: "vpn.example.org", RemotePort: 1194, Protocol: "udp",
		ServerName: "vpn.example.org", TunnelAddress: "10.253.17.10", RenewalToken: testToken,
		CAPEM:          string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: caDER})),
		CertificatePEM: string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: leafDER})), ExpiresAt: expiry}
}

func TestPairViaPrivateSocketPersistsKeyAndRenewal(t *testing.T) {
	now := time.Now().Round(time.Second)
	var renewed atomic.Bool
	customerName := strings.Repeat("𠮷", 255)
	enrollmentCode := testToken + "." + base64.RawURLEncoding.EncodeToString([]byte(customerName))
	service := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fields := map[string]string{}
		if json.NewDecoder(r.Body).Decode(&fields) != nil || fields["csrPem"] == "" {
			w.WriteHeader(http.StatusBadRequest)
			t.Error("unexpected enrollment fields")
			return
		}
		siteID, expiry := "site-a", now.Add(2*24*time.Hour)
		switch r.URL.Path {
		case "/api/site-vpn/enroll":
			if _, exists := fields["expectedSiteId"]; exists {
				t.Error("pairing must use only the site specified by the enrollment code")
			}
			if fields["code"] == testToken+"other" {
				siteID = "site-b"
			} else if fields["code"] != enrollmentCode {
				w.WriteHeader(http.StatusForbidden)
				return
			}
		case "/api/site-vpn/renew":
			if _, hasExpectedSite := fields["expectedSiteId"]; hasExpectedSite {
				t.Error("renewal should infer the site from its token")
			}
			if fields["renewalToken"] != testToken {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			renewed.Store(true)
			expiry = now.Add(90 * 24 * time.Hour)
		default:
			w.WriteHeader(http.StatusNotFound)
			return
		}
		credentials := issueTestCredential(t, siteID, fields["csrPem"], expiry)
		if r.URL.Path == "/api/site-vpn/enroll" {
			credentials.CustomerName = customerName
		} else {
			credentials.RenewalToken = ""
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "data": credentials})
	}))
	defer service.Close()
	dir := t.TempDir()
	ca := filepath.Join(dir, "gva-ca.pem")
	if err := os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: service.Certificate().Raw}), 0600); err != nil {
		t.Fatal(err)
	}
	c, err := newConnector(connectorSettings{origin: service.URL, target: "nightingale:9443", directory: dir, port: "8443", caFile: ca})
	if err != nil {
		t.Fatal(err)
	}
	socket := filepath.Join(dir, "control.sock")
	ln, err := controlListener(socket)
	if err != nil {
		t.Fatal(err)
	}
	server := &http.Server{Handler: c.control()}
	defer server.Close()
	go server.Serve(ln)
	ctx := context.Background()
	status, err := sitevpn.Call(ctx, socket, nil)
	if err != nil || !status.Enabled || status.State != "unpaired" {
		t.Fatalf("initial status %v %v", status, err)
	}
	if _, err := sitevpn.Call(ctx, socket, &sitevpn.PairRequest{Code: strings.Repeat("x", 32)}); err == nil {
		t.Fatal("unexpected enrollment success")
	}
	status, err = sitevpn.Call(ctx, socket, &sitevpn.PairRequest{Code: enrollmentCode})
	if err != nil || status.SiteID != "site-a" || status.ExpiresAt == "" || status.CustomerName != customerName {
		t.Fatalf("pair status %v %v", status, err)
	}
	for _, name := range []string{privateKeyName, credentialName, "control.sock"} {
		info, err := os.Stat(filepath.Join(dir, name))
		if err != nil || info.Mode().Perm() != 0600 {
			t.Fatalf("expected private %s: %v", name, err)
		}
	}
	reopened, err := newConnector(connectorSettings{origin: service.URL, target: "nightingale:9443", directory: dir, port: "8443", caFile: ca})
	if err != nil {
		t.Fatal(err)
	}
	old, key, _ := reopened.snapshot()
	profile, err := vpnProfile(old, key)
	if err != nil || !strings.Contains(string(profile), "route-nopull\n") ||
		!strings.Contains(string(profile), "verify-x509-name vpn.example.org name\n") ||
		!strings.Contains(string(profile), "dev n9evpn0\n") {
		t.Fatalf("expected fixed client profile, error %v", err)
	}
	reopened.renew(ctx)
	current, _, _ := reopened.snapshot()
	if !renewed.Load() || current.RenewalToken != testToken || !current.ExpiresAt.After(old.ExpiresAt) || current.CustomerName != customerName {
		t.Fatal("certificate renewal was not persisted")
	}
	current.RemoteHost = "vpn.example.org\nscript-security 3"
	if current.validate(key, now, true) == nil {
		t.Fatal("accepted OpenVPN directive injection")
	}
	current.RemoteHost = old.RemoteHost
	current.CAPEM += "\n</ca>\nscript-security 3"
	if current.validate(key, now, true) == nil {
		t.Fatal("accepted a PEM trailer")
	}
	status, err = sitevpn.Call(ctx, socket, &sitevpn.PairRequest{Code: testToken + "other"})
	if err != nil || status.SiteID != "site-b" {
		t.Fatalf("valid code did not select the new site: %+v, %v", status, err)
	}
	switched, err := newConnector(connectorSettings{origin: service.URL, directory: dir, port: "8443", caFile: ca})
	if err != nil {
		t.Fatal(err)
	}
	if status := switched.appliedStatus(); status.SiteID != "site-b" {
		t.Fatalf("replacement was not persisted: %+v", status)
	}
}

func TestEnrollmentNeverFollowsRedirect(t *testing.T) {
	var followed atomic.Bool
	target := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		followed.Store(true)
		w.WriteHeader(http.StatusOK)
	}))
	defer target.Close()
	origin := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fields := map[string]string{}
		if json.NewDecoder(r.Body).Decode(&fields) != nil || fields["code"] != testToken {
			t.Error("expected the enrollment code")
		}
		http.Redirect(w, r, target.URL, http.StatusTemporaryRedirect)
	}))
	defer origin.Close()
	dir := t.TempDir()
	ca := filepath.Join(dir, "gva-ca.pem")
	if err := os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: origin.Certificate().Raw}), 0600); err != nil {
		t.Fatal(err)
	}
	c, err := newConnector(connectorSettings{origin: origin.URL, target: "nightingale:9443", directory: dir, port: "8443", caFile: ca})
	if err != nil {
		t.Fatal(err)
	}
	if reason := c.pair(context.Background(), testToken); reason != "enrollment_rejected" || followed.Load() {
		t.Fatalf("redirect attempt returned %s, forwarded %t", reason, followed.Load())
	}
}

func TestManagementAndRawTCPRelay(t *testing.T) {
	socket := filepath.Join(t.TempDir(), "management.sock")
	ln, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for _, lines := range []string{"1,CONNECTED,SUCCESS,10.253.17.10,peer\nEND\n",
			"1,CONNECTED,SUCCESS,10.253.17.10,peer\n2,RECONNECTING,tls-error,,\nEND\n"} {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			_, _ = fmt.Fprint(conn, lines)
			buf := make([]byte, 64)
			_, _ = conn.Read(buf)
			_ = conn.Close()
		}
	}()
	if !managementConnected(socket, "10.253.17.10") || managementConnected(socket, "10.253.17.10") {
		t.Fatal("management state did not track current connectivity")
	}
	upstream, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer upstream.Close()
	incoming, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer incoming.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go acceptRelay(ctx, incoming.(*net.TCPListener), upstream.Addr().String())
	go func() {
		conn, err := upstream.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		data, _ := io.ReadAll(conn)
		_, _ = conn.Write(data)
	}()
	conn, err := net.Dial("tcp", incoming.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(2 * time.Second))
	expected := "\x00\x16\x03\x01 end-to-end TLS bytes \xff"
	_, _ = conn.Write([]byte(expected))
	_ = conn.(*net.TCPConn).CloseWrite()
	actual, err := io.ReadAll(conn)
	if err != nil || string(actual) != expected {
		t.Fatalf("relay altered bytes or did not close: %v", err)
	}
}

func TestVPNConnectionTestRejectsStaleConnectedState(t *testing.T) {
	c := &connector{
		directory: t.TempDir(),
		credential: credential{
			SiteID: "test-site", SiteName: "GVA 站点", ExpiresAt: time.Now().Add(time.Hour),
			RemoteHost: "vpn.example.test", RemotePort: 1194, Protocol: "udp", TunnelAddress: "10.253.17.10",
		},
		key: &ecdsa.PrivateKey{}, generation: 1, running: true, connected: true,
	}
	if status := c.appliedStatus(); status.State != "connected" || status.SiteName != "GVA 站点" || status.TunnelAddress != "10.253.17.10" {
		t.Fatalf("expected cached connected state, got %+v", status)
	}

	response := httptest.NewRecorder()
	c.control().ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/test", nil))
	var reply sitevpn.Reply
	if err := json.Unmarshal(response.Body.Bytes(), &reply); err != nil {
		t.Fatal(err)
	}
	if response.Code != http.StatusOK || reply.Status.State != "disconnected" ||
		reply.Status.TunnelAddress != "" || reply.Status.SiteName != "GVA 站点" ||
		reply.Status.Problem != "tunnel_unavailable" || reply.Status.Server != "vpn.example.test:1194" {
		t.Fatalf("live test accepted a disconnected tunnel: %d %+v", response.Code, reply)
	}
}

func TestDeleteConnectionClearsPairingAcrossRestart(t *testing.T) {
	settings := connectorSettings{origin: "https://gva.example.test", directory: t.TempDir(), port: "8443"}
	c, err := newConnector(settings)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{privateKeyName, profileName} {
		if err := writePrivate(settings.directory, name, []byte("test material")); err != nil {
			t.Fatal(err)
		}
	}
	if err := c.publish(credential{SiteID: "test-site", ExpiresAt: time.Now().Add(time.Hour)}, nil); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		c.supervise(ctx)
	}()
	t.Cleanup(func() {
		cancel()
		<-done
	})
	socket := filepath.Join(t.TempDir(), "connector.sock")
	listener, err := controlListener(socket)
	if err != nil {
		t.Fatal(err)
	}
	server := &http.Server{Handler: c.control()}
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(func() { _ = server.Close() })

	c.operation.Lock()
	_, err = sitevpn.Delete(ctx, socket)
	c.operation.Unlock()
	if err == nil || err.Error() != "operation_pending" || c.appliedStatus().SiteID != "test-site" {
		t.Fatalf("deletion raced with another operation: %v", err)
	}

	for attempt := 0; attempt < 2; attempt++ {
		status, err := sitevpn.Delete(ctx, socket)
		if err != nil || !status.Enabled || status.State != "unpaired" || status.SiteID != "" {
			t.Fatalf("delete attempt %d: %+v, %v", attempt, status, err)
		}
	}
	for _, name := range []string{credentialName, privateKeyName, profileName} {
		if _, err := os.Stat(filepath.Join(settings.directory, name)); !os.IsNotExist(err) {
			t.Fatalf("expected %s to be deleted, got %v", name, err)
		}
	}
	reopened, err := newConnector(settings)
	if err != nil || reopened.appliedStatus().State != "unpaired" {
		t.Fatalf("connector did not reopen unpaired: %v", err)
	}
}

func TestEnableSwitchPreservesPairingAndSurvivesRestart(t *testing.T) {
	settings := connectorSettings{origin: "https://gva.example.test", directory: t.TempDir(), port: "8443"}
	c, err := newConnector(settings)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); c.supervise(ctx) }()
	defer func() { cancel(); <-done }()
	socket := filepath.Join(t.TempDir(), "control.sock")
	listener, err := controlListener(socket)
	if err != nil {
		t.Fatal(err)
	}
	server := &http.Server{Handler: c.control()}
	go func() { _ = server.Serve(listener) }()
	defer server.Close()
	// No VPN process is needed to verify retained pairing and persisted intent.
	if err := c.publish(credential{SiteID: "retained-site", ExpiresAt: time.Now().Add(time.Hour)}, nil); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(settings.directory, credentialName))
	if err != nil {
		t.Fatal(err)
	}
	status, err := sitevpn.SetEnabled(ctx, socket, false)
	if err != nil || status.Enabled || status.State != "disabled" || !status.Configured {
		t.Fatalf("disable: %+v %v", status, err)
	}
	if problem := c.pair(ctx, testToken); problem != "connector_disabled" {
		t.Fatalf("disabled pairing: %s", problem)
	}
	status, err = sitevpn.Test(ctx, socket)
	if err != nil || status.State != "disabled" || status.TunnelAddress != "" {
		t.Fatalf("disabled test: %+v %v", status, err)
	}
	retained, err := os.ReadFile(filepath.Join(settings.directory, credentialName))
	if err != nil || string(retained) != string(raw) {
		t.Fatal("disable changed pairing")
	}
	// Remove only the test's deliberately incomplete credential before reopening.
	if err := os.Remove(filepath.Join(settings.directory, credentialName)); err != nil {
		t.Fatal(err)
	}
	reopened, err := newConnector(settings)
	if err != nil || reopened.appliedStatus().Enabled {
		t.Fatalf("disabled intent lost after restart: %v", err)
	}
	status, err = sitevpn.SetEnabled(ctx, socket, true)
	if err != nil || !status.Enabled || status.SiteID != "retained-site" {
		t.Fatalf("enable lost pairing: %+v %v", status, err)
	}
	reopened, err = newConnector(settings)
	if err != nil || !reopened.appliedStatus().Enabled {
		t.Fatalf("enabled intent lost after restart: %v", err)
	}
}

func TestEnableSwitchRejectsMissingBoolean(t *testing.T) {
	c := &connector{}
	for _, body := range []string{`{}`, `{"enabled":null}`, `{"enabled":"true"}`} {
		response := httptest.NewRecorder()
		c.control().ServeHTTP(response, httptest.NewRequest(http.MethodPut, "/enabled", strings.NewReader(body)))
		if response.Code != http.StatusBadRequest {
			t.Fatalf("accepted %s: %d", body, response.Code)
		}
	}
}

func TestDisableWaitsForSessionAndClosesRelay(t *testing.T) {
	c := &connector{directory: t.TempDir(), running: true, connected: true}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	var relayClosed atomic.Bool
	session := &vpnSession{cancel: cancel, done: done, relay: func() { relayClosed.Store(true) }}
	go func() { <-ctx.Done(); done <- nil }()
	if problem := c.applyEnabled(&session, false); problem != "" {
		t.Fatal(problem)
	}
	if session != nil || !relayClosed.Load() || c.appliedStatus().Enabled || c.connected || c.running {
		t.Fatal("disabled before session and relay stopped")
	}
}
