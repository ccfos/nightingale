//go:build linux

package main

import (
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

func configuredSiteGateway(m manifest) (*httputil.ReverseProxy, error) {
	if m.SiteGatewayAddress == "" {
		return nil, nil
	}
	name, err := url.Parse("https://" + m.SiteGatewayHost)
	if err != nil || m.Role != "development" || m.SiteGatewayHost == "" || name.Hostname() != m.SiteGatewayHost ||
		name.Path != "" || name.User != nil || name.RawQuery != "" || name.ForceQuery || name.Fragment != "" ||
		m.SiteGatewayCAFile == "" || !isLoopbackPort(m.SiteGatewayAddress) {
		return nil, fmt.Errorf("site gateway requires an explicit HTTPS development host and loopback endpoint")
	}
	certificates, err := os.ReadFile(m.SiteGatewayCAFile)
	if err != nil {
		return nil, fmt.Errorf("cannot read site gateway CA: %w", err)
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(certificates) {
		return nil, fmt.Errorf("invalid site gateway CA")
	}
	target := &url.URL{Scheme: "https", Host: m.SiteGatewayAddress}
	proxy := httputil.NewSingleHostReverseProxy(target)
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	transport.TLSClientConfig = &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: roots}
	transport.ResponseHeaderTimeout = 20 * time.Second
	proxy.Transport = transport
	proxy.ErrorHandler = func(w http.ResponseWriter, _ *http.Request, _ error) {
		http.Error(w, "Preview maintenance entry is unavailable.", http.StatusBadGateway)
	}
	return proxy, nil
}

func validPreviewHTTPSProxy(raw string) bool {
	upstream, err := url.Parse(raw)
	return err == nil && upstream.Scheme == "http" && upstream.User == nil &&
		upstream.Path == "" && upstream.RawQuery == "" && !upstream.ForceQuery &&
		upstream.Fragment == "" && isLoopbackPort(upstream.Host)
}

func isLoopbackPort(address string) bool {
	host, port, err := net.SplitHostPort(address)
	if err != nil || host != "127.0.0.1" {
		return false
	}
	number, err := strconv.Atoi(port)
	return err == nil && number >= 1024 && number <= 65535
}

func siteGatewayPath(path string) bool {
	return path == "/access" || strings.HasPrefix(path, "/access/") ||
		path == "/site/v17" || strings.HasPrefix(path, "/site/v17/")
}

func removeSiteCookies(r *http.Request) {
	for _, value := range r.Header.Values("Cookie") {
		if strings.Contains(value, "__Host-v17_") {
			cookies := r.Cookies()
			r.Header.Del("Cookie")
			for _, cookie := range cookies {
				if !strings.HasPrefix(cookie.Name, "__Host-v17_") {
					r.AddCookie(cookie)
				}
			}
			return
		}
	}
}

func hasManagedBrowser(r *http.Request) bool {
	_, marker := r.Cookie("__Host-v17_remote")
	_, session := r.Cookie("__Host-v17_gateway")
	return marker == nil || session == nil
}
