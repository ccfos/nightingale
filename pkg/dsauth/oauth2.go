package dsauth

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net/http"
	"net/url"
	"sync"
	"time"

	"golang.org/x/oauth2"
	"golang.org/x/oauth2/clientcredentials"
)

const tokenRequestTimeout = 30 * time.Second

type tokenFetcher interface {
	Token(ctx context.Context) (*oauth2.Token, error)
}

type tokenFetcherFunc func(ctx context.Context) (*oauth2.Token, error)

func (f tokenFetcherFunc) Token(ctx context.Context) (*oauth2.Token, error) {
	return f(ctx)
}

func newOAuth2RoundTripper(base http.RoundTripper, c OAuth2Config) http.RoundTripper {
	cc := &clientcredentials.Config{
		ClientID:     c.ClientId,
		ClientSecret: c.ClientSecret,
		TokenURL:     c.TokenURL,
		Scopes:       c.Scopes,
	}
	if len(c.EndpointParams) > 0 {
		cc.EndpointParams = url.Values{}
		for k, v := range c.EndpointParams {
			cc.EndpointParams.Set(k, v)
		}
	}

	// Reuse proxy and TLS settings from the datasource transport, while
	// clearing datasource-specific ServerName and allowing system roots in
	// addition to any private CA so public OAuth2 IdPs remain reachable.
	tokenTransport := oauth2TokenTransport(base, c.TokenURL)
	httpClient := &http.Client{
		Transport: tokenTransport,
		Timeout:   tokenRequestTimeout,
	}
	fetch := tokenFetcherFunc(func(ctx context.Context) (*oauth2.Token, error) {
		return cc.Token(context.WithValue(ctx, oauth2.HTTPClient, httpClient))
	})
	rt := newTokenRoundTripper(base, fetch)
	if tokenTransport != base {
		rt.tokenTransport = tokenTransport
	}
	return rt
}

func oauth2TokenTransport(base http.RoundTripper, tokenURL string) http.RoundTripper {
	tr, ok := base.(*http.Transport)
	if !ok || tr.TLSClientConfig == nil {
		return base
	}
	cfg := tr.TLSClientConfig
	needsClone := cfg.ServerName != "" || (cfg.RootCAs != nil && !cfg.InsecureSkipVerify)
	if !needsClone {
		return base
	}

	var tokenHost string
	if u, err := url.Parse(tokenURL); err == nil {
		tokenHost = u.Hostname()
	}

	cloned := tr.Clone()
	tlsCfg := cloned.TLSClientConfig
	tlsCfg.ServerName = ""
	if tlsCfg.RootCAs != nil && !tlsCfg.InsecureSkipVerify && tlsCfg.VerifyConnection == nil && tlsCfg.VerifyPeerCertificate == nil {
		customRoots := tlsCfg.RootCAs
		tlsCfg.RootCAs = nil
		tlsCfg.InsecureSkipVerify = true
		tlsCfg.VerifyConnection = func(cs tls.ConnectionState) error {
			if len(cs.PeerCertificates) == 0 {
				return errors.New("tls: server sent no certificates")
			}
			intermediates := x509.NewCertPool()
			for _, cert := range cs.PeerCertificates[1:] {
				intermediates.AddCert(cert)
			}
			// crypto/tls omits IP literals from SNI, leaving cs.ServerName empty;
			// fall back to tokenHost so IP SAN verification is never skipped.
			dnsName := cs.ServerName
			if dnsName == "" {
				dnsName = tokenHost
			}
			opts := x509.VerifyOptions{
				DNSName:       dnsName,
				Intermediates: intermediates,
				Roots:         customRoots,
			}
			_, customErr := cs.PeerCertificates[0].Verify(opts)
			if customErr == nil {
				return nil
			}
			opts.Roots = nil
			_, sysErr := cs.PeerCertificates[0].Verify(opts)
			if sysErr == nil {
				return nil
			}
			var unknownAuth x509.UnknownAuthorityError
			if !errors.As(customErr, &unknownAuth) {
				return customErr
			}
			return sysErr
		}
	}
	return cloned
}

type tokenCall struct {
	done    chan struct{}
	tok     *oauth2.Token
	err     error
	waiters int
	cancel  context.CancelFunc
}

// tokenRoundTripper caches bearer tokens from src, classifies fetch errors,
// and lets callers abort on req.Context() cancellation without disrupting
// concurrent requests sharing the same refresh.
type tokenRoundTripper struct {
	base           http.RoundTripper
	tokenTransport http.RoundTripper
	src            tokenFetcher
	errCode        string

	mu       sync.Mutex
	tok      *oauth2.Token
	inFlight *tokenCall
}

func newTokenRoundTripper(base http.RoundTripper, src tokenFetcher) *tokenRoundTripper {
	return newTokenRoundTripperWithCode(base, src, CodeTokenFailed)
}

func newTokenRoundTripperWithCode(base http.RoundTripper, src tokenFetcher, errCode string) *tokenRoundTripper {
	if errCode == "" {
		errCode = CodeTokenFailed
	}
	return &tokenRoundTripper{base: base, src: src, errCode: errCode}
}

func (rt *tokenRoundTripper) getToken(ctx context.Context) (*oauth2.Token, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	rt.mu.Lock()
	if rt.tok.Valid() {
		tok := rt.tok
		rt.mu.Unlock()
		return tok, nil
	}
	call := rt.inFlight
	if call == nil {
		fetchCtx, cancel := context.WithTimeout(context.Background(), tokenRequestTimeout)
		call = &tokenCall{
			done:   make(chan struct{}),
			cancel: cancel,
		}
		rt.inFlight = call
		go func() {
			defer cancel()
			tok, err := rt.src.Token(fetchCtx)

			rt.mu.Lock()
			if err == nil && tok != nil {
				rt.tok = tok
			}
			if rt.inFlight == call {
				rt.inFlight = nil
			}
			call.tok, call.err = tok, err
			close(call.done)
			rt.mu.Unlock()
		}()
	}
	call.waiters++
	rt.mu.Unlock()

	select {
	case <-call.done:
		return call.tok, call.err
	case <-ctx.Done():
		rt.mu.Lock()
		call.waiters--
		if call.waiters == 0 && rt.inFlight == call {
			// Every waiting caller gave up; cancel the upstream token fetch so
			// unreachable endpoints don't stay open in the background.
			call.cancel()
			rt.inFlight = nil
		}
		rt.mu.Unlock()
		return nil, ctx.Err()
	}
}

func (rt *tokenRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	tok, err := rt.getToken(req.Context())
	if err != nil {
		if req.Body != nil {
			req.Body.Close()
		}
		return nil, newError(rt.errCode, err)
	}
	r := req.Clone(req.Context())
	tok.SetAuthHeader(r)
	return rt.base.RoundTrip(r)
}

func (rt *tokenRoundTripper) CloseIdleConnections() {
	closeIdle(rt.base)
	if rt.tokenTransport != nil {
		closeIdle(rt.tokenTransport)
	}
}
