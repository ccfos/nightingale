package oidcx

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/ccfos/nightingale/v6/storage"

	oidc "github.com/coreos/go-oidc"
	"golang.org/x/oauth2"
)

type SsoClient struct {
	Enable          bool
	Verifier        *oidc.IDTokenVerifier
	Config          oauth2.Config
	SsoAddr         string
	SsoLogoutAddr   string
	CallbackAddr    string
	CoverAttributes bool
	DisplayName     string
	Attributes      struct {
		Username string
		Nickname string
		Phone    string
		Email    string
	}
	DefaultRoles []string
	DefaultTeams []int64

	Ctx      context.Context
	Provider *oidc.Provider
	sync.RWMutex
}

type Config struct {
	Enable          bool
	DisplayName     string
	RedirectURL     string
	SsoAddr         string
	SsoLogoutAddr   string
	ClientId        string
	ClientSecret    string
	CoverAttributes bool
	SkipTlsVerify   bool
	ProxyURL        string
	BackchannelURL  string
	Attributes      struct {
		Username string
		Nickname string
		Phone    string
		Email    string
	}
	DefaultRoles []string
	DefaultTeams []int64
	Scopes       []string
}

func New(cf Config) (*SsoClient, error) {
	var s = &SsoClient{}
	if !cf.Enable {
		return s, nil
	}
	err := s.Reload(cf)
	return s, err
}

func (s *SsoClient) Reload(cf Config) error {
	s.Lock()
	defer s.Unlock()
	if !cf.Enable {
		s.Enable = cf.Enable
		return nil
	}

	if cf.Attributes.Username == "" {
		cf.Attributes.Username = "sub"
	}

	s.Enable = cf.Enable
	s.SsoAddr = cf.SsoAddr
	s.SsoLogoutAddr = cf.SsoLogoutAddr
	s.CallbackAddr = cf.RedirectURL
	s.CoverAttributes = cf.CoverAttributes
	s.Attributes.Username = cf.Attributes.Username
	s.Attributes.Nickname = cf.Attributes.Nickname
	s.Attributes.Phone = cf.Attributes.Phone
	s.Attributes.Email = cf.Attributes.Email
	s.DisplayName = cf.DisplayName
	s.DefaultRoles = cf.DefaultRoles
	s.DefaultTeams = cf.DefaultTeams
	client, err := oidcHTTPClient(cf)
	if err != nil {
		return err
	}
	// Keep the provider's JWKS context alive after discovery, while still
	// bounding discovery, key loads, token exchange and userinfo HTTP calls.
	s.Ctx = context.WithValue(context.Background(), oauth2.HTTPClient, client)
	provider, err := oidc.NewProvider(s.Ctx, cf.SsoAddr)
	if err != nil {
		return err
	}
	oidcConfig := &oidc.Config{
		ClientID: cf.ClientId,
	}

	s.Verifier = provider.Verifier(oidcConfig)
	s.Provider = provider
	s.Config = oauth2.Config{
		ClientID:     cf.ClientId,
		ClientSecret: cf.ClientSecret,
		Endpoint:     provider.Endpoint(),
		RedirectURL:  cf.RedirectURL,
		Scopes:       cf.Scopes,
	}

	if len(s.Config.Scopes) == 0 {
		s.Config.Scopes = []string{oidc.ScopeOpenID, "profile", "email", "phone"}
	}

	return nil
}

func oidcHTTPClient(cf Config) (*http.Client, error) {
	if cf.ProxyURL != "" && cf.BackchannelURL != "" {
		return nil, fmt.Errorf("OIDC ProxyURL and BackchannelURL cannot be combined")
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	if cf.SkipTlsVerify {
		transport.TLSClientConfig = &tls.Config{InsecureSkipVerify: true}
	}
	client := &http.Client{Transport: transport, Timeout: 10 * time.Second}
	if cf.ProxyURL != "" {
		proxy, err := url.Parse(cf.ProxyURL)
		if err != nil || proxy.Hostname() == "" || (proxy.Scheme != "http" && proxy.Scheme != "https") ||
			proxy.User != nil || proxy.Path != "" || proxy.RawQuery != "" || proxy.Fragment != "" {
			return nil, fmt.Errorf("invalid OIDC proxy URL")
		}
		transport.Proxy = http.ProxyURL(proxy)
	}
	if cf.BackchannelURL != "" {
		issuer, err := url.Parse(cf.SsoAddr)
		if err != nil || issuer.Scheme != "https" || issuer.Hostname() == "" {
			return nil, fmt.Errorf("OIDC backchannel requires a public HTTPS issuer")
		}
		backend, err := url.Parse(cf.BackchannelURL)
		if err != nil || backend.Hostname() == "" ||
			(backend.Scheme != "https" && (backend.Scheme != "http" || !net.ParseIP(backend.Hostname()).IsLoopback())) ||
			backend.User != nil || (backend.Path != "" && backend.Path != "/") || backend.RawQuery != "" || backend.Fragment != "" {
			return nil, fmt.Errorf("OIDC backchannel must be an HTTPS or loopback HTTP origin")
		}
		transport.Proxy = nil
		client.Transport = backchannelTransport{transport: transport, issuer: issuer, backend: backend}
	}
	return client, nil
}

// Keep public issuer verification and authorization URLs while routing
// requests under the issuer path to the configured server-side origin.
type backchannelTransport struct {
	transport http.RoundTripper
	issuer    *url.URL
	backend   *url.URL
}

func (t backchannelTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	path := strings.TrimRight(t.issuer.Path, "/")
	if req.URL.Scheme != t.issuer.Scheme || req.URL.Host != t.issuer.Host ||
		(req.URL.Path != path && !strings.HasPrefix(req.URL.Path, path+"/")) {
		return t.transport.RoundTrip(req)
	}
	local := req.Clone(req.Context())
	local.Host = req.URL.Host
	local.URL.Scheme, local.URL.Host = t.backend.Scheme, t.backend.Host
	local.Header.Set("X-Forwarded-Host", req.URL.Host)
	local.Header.Set("X-Forwarded-Proto", req.URL.Scheme)
	return t.transport.RoundTrip(local)
}

func (s *SsoClient) GetDisplayName() string {
	s.RLock()
	defer s.RUnlock()
	if !s.Enable {
		return ""
	}

	return s.DisplayName
}

func (s *SsoClient) GetSsoLogoutAddr(idToken string) string {
	s.RLock()
	defer s.RUnlock()
	if !s.Enable {
		return ""
	}

	return s.replaceIdTokenTemplate(s.SsoLogoutAddr, idToken)
}

// replaceIdTokenTemplate 替换登出 URL 中的 {{$__id_token__}} 模板变量
func (s *SsoClient) replaceIdTokenTemplate(logoutAddr, idToken string) string {
	if idToken == "" {
		return logoutAddr
	}
	return strings.ReplaceAll(logoutAddr, "{{$__id_token__}}", idToken)
}

func wrapStateKey(key string) string {
	return "n9e_oidc_" + key
}

type loginFlow struct {
	Redirect string
	Browser  string
	Verifier string
	Nonce    string
}

func flowToken() string {
	var bytes [32]byte
	_, _ = rand.Read(bytes[:])
	return base64.RawURLEncoding.EncodeToString(bytes[:])
}

// Authorize retains the protocol entry point for non-browser callers.
func (s *SsoClient) Authorize(redis storage.Redis, redirect string) (string, error) {
	return s.AuthorizeBrowser(context.Background(), redis, redirect, "")
}

// AuthorizeBrowser binds the authorization code transaction to its caller.
func (s *SsoClient) AuthorizeBrowser(ctx context.Context, redis storage.Redis, redirect, browser string) (string, error) {
	return s.authorizeBrowser(ctx, redis, redirect, browser, nil)
}

// AuthorizeInteractiveBrowser shows the credential form even when another account owns the provider session.
func (s *SsoClient) AuthorizeInteractiveBrowser(ctx context.Context, redis storage.Redis, redirect, browser string) (string, error) {
	return s.authorizeBrowser(ctx, redis, redirect, browser, []oauth2.AuthCodeOption{oauth2.SetAuthURLParam("prompt", "login")})
}

// AuthorizeSilentBrowser reuses an existing provider session without requesting a login page.
func (s *SsoClient) AuthorizeSilentBrowser(ctx context.Context, redis storage.Redis, redirect, browser string) (string, error) {
	return s.authorizeBrowser(ctx, redis, redirect, browser, []oauth2.AuthCodeOption{oauth2.SetAuthURLParam("prompt", "none")})
}

func (s *SsoClient) authorizeBrowser(ctx context.Context, redis storage.Redis, redirect, browser string, options []oauth2.AuthCodeOption) (string, error) {
	s.RLock()
	defer s.RUnlock()
	if !s.Enable || s.Provider == nil || redis == nil {
		return "", errors.New("OIDC unavailable")
	}
	state := flowToken()
	flow := loginFlow{Redirect: redirect, Browser: browser, Nonce: flowToken(), Verifier: flowToken()}
	payload, err := json.Marshal(flow)
	if err != nil {
		return "", err
	}
	if err := redis.Set(ctx, wrapStateKey(state), payload, 5*time.Minute).Err(); err != nil {
		return "", err
	}
	challenge := sha256.Sum256([]byte(flow.Verifier))
	options = append(options, oidc.Nonce(flow.Nonce),
		oauth2.SetAuthURLParam("code_challenge", base64.RawURLEncoding.EncodeToString(challenge[:])),
		oauth2.SetAuthURLParam("code_challenge_method", "S256"))
	return s.Config.AuthCodeURL(state, options...), nil
}

func (s *SsoClient) Callback(redis storage.Redis, ctx context.Context, code, state string) (*CallbackOutput, error) {
	return s.CallbackBrowser(ctx, redis, code, state, "")
}

// CallbackBrowser validates and consumes state before contacting the provider.
func (s *SsoClient) CallbackBrowser(ctx context.Context, redis storage.Redis, code, state, browser string) (*CallbackOutput, error) {
	if code == "" {
		return nil, errors.New("invalid OIDC transaction")
	}
	flow, err := takeBrowserFlow(ctx, redis, state, browser)
	if err != nil {
		return nil, err
	}
	result, err := s.exchangeUser(ctx, code, flow.Verifier, flow.Nonce)
	if err != nil {
		return nil, err
	}
	result.Redirect = flow.Redirect
	return result, nil
}

// DiscardBrowser consumes a bound state when the provider returns an error.
func (s *SsoClient) DiscardBrowser(ctx context.Context, redis storage.Redis, state, browser string) error {
	_, err := takeBrowserFlow(ctx, redis, state, browser)
	return err
}

func takeBrowserFlow(ctx context.Context, redis storage.Redis, state, browser string) (loginFlow, error) {
	if len(state) != 43 || redis == nil {
		return loginFlow{}, errors.New("invalid OIDC transaction")
	}
	key := wrapStateKey(state)
	prior, err := redis.Get(ctx, key).Result()
	var flow loginFlow
	if err != nil || json.Unmarshal([]byte(prior), &flow) != nil || flow.Nonce == "" || flow.Verifier == "" ||
		subtle.ConstantTimeCompare([]byte(flow.Browser), []byte(browser)) != 1 {
		return loginFlow{}, errors.New("invalid OIDC transaction")
	}
	consumed, err := redis.GetDel(ctx, key).Result()
	if err != nil || consumed != prior {
		return loginFlow{}, errors.New("invalid OIDC transaction")
	}
	return flow, nil
}

type CallbackOutput struct {
	Issuer      string `json:"-"`
	Subject     string `json:"-"`
	Redirect    string `json:"redirect"`
	Msg         string `json:"msg"`
	AccessToken string `json:"accessToken"`
	IdToken     string `json:"idToken"`
	Username    string `json:"username"`
	Nickname    string `json:"nickname"`
	Phone       string `yaml:"phone"`
	Email       string `yaml:"email"`
}

func (s *SsoClient) exchangeUser(ctx context.Context, code, verifier, nonce string) (*CallbackOutput, error) {
	s.RLock()
	defer s.RUnlock()

	if !s.Enable || s.Provider == nil || s.Verifier == nil {
		return nil, errors.New("OIDC unavailable")
	}
	if s.Ctx != nil {
		if client, ok := s.Ctx.Value(oauth2.HTTPClient).(*http.Client); ok {
			ctx = context.WithValue(ctx, oauth2.HTTPClient, client)
		}
	}
	oauth2Token, err := s.Config.Exchange(ctx, code, oauth2.SetAuthURLParam("code_verifier", verifier))
	if err != nil {
		return nil, errors.New("OIDC token exchange failed")
	}

	rawIDToken, ok := oauth2Token.Extra("id_token").(string)
	if !ok {
		return nil, errors.New("OIDC provider returned no ID token")
	}
	idToken, err := s.Verifier.Verify(ctx, rawIDToken)
	if err != nil {
		return nil, errors.New("OIDC ID token verification failed")
	}
	if idToken.Subject == "" || subtle.ConstantTimeCompare([]byte(idToken.Nonce), []byte(nonce)) != 1 {
		return nil, errors.New("OIDC subject or nonce verification failed")
	}

	data := map[string]interface{}{}
	if err := idToken.Claims(&data); err != nil {
		return nil, errors.New("OIDC identity claims are invalid")
	}
	party := extractClaim(data, "azp")
	if (len(idToken.Audience) > 1 || party != "") && party != s.Config.ClientID {
		return nil, errors.New("OIDC authorized party mismatch")
	}

	output := &CallbackOutput{
		Issuer:      idToken.Issuer,
		Subject:     idToken.Subject,
		AccessToken: oauth2Token.AccessToken,
		IdToken:     rawIDToken,
		Username:    extractClaim(data, s.Attributes.Username),
		Nickname:    extractClaim(data, s.Attributes.Nickname),
		Phone:       extractClaim(data, s.Attributes.Phone),
		Email:       extractClaim(data, s.Attributes.Email),
	}

	userInfo, err := s.Provider.UserInfo(ctx, oauth2.StaticTokenSource(oauth2Token))
	if err != nil || userInfo == nil {
		return output, nil
	}
	if userInfo.Subject != idToken.Subject {
		return nil, errors.New("OIDC userinfo subject mismatch")
	}
	if output.Email == "" {
		output.Email = userInfo.Email
	}

	data = map[string]interface{}{}
	_ = userInfo.Claims(&data)

	if output.Nickname == "" {
		output.Nickname = extractClaim(data, s.Attributes.Nickname)
	}

	if output.Phone == "" {
		output.Phone = extractClaim(data, s.Attributes.Phone)
	}

	return output, nil
}

// VerifyAccessToken validates an external IdP-issued OAuth access token in
// Resource Server mode and maps it to the configured user attributes. It reuses
// the OIDC login provider's JWKS to check the token signature, the issuer and
// the expiry, and requires the token's `aud` to contain audience (this n9e
// service's resource identifier) so a token minted for another application
// cannot be replayed here. The returned CallbackOutput carries only the
// user-identity fields; the token fields are left empty.
func (s *SsoClient) VerifyAccessToken(ctx context.Context, rawToken, audience string) (*CallbackOutput, error) {
	s.RLock()
	defer s.RUnlock()

	if !s.Enable || s.Provider == nil {
		return nil, fmt.Errorf("oidc is not enabled")
	}
	if audience == "" {
		return nil, fmt.Errorf("rs audience is not configured")
	}

	// A verifier bound to the resource audience — separate from s.Verifier,
	// whose audience is the OIDC login client id. The provider's remote JWKS is
	// shared, so this allocation does no network I/O.
	verifier := s.Provider.Verifier(&oidc.Config{ClientID: audience})
	token, err := verifier.Verify(ctx, rawToken)
	if err != nil {
		return nil, err
	}

	data := map[string]interface{}{}
	if err := token.Claims(&data); err != nil {
		return nil, fmt.Errorf("failed to parse access token claims: %v", err)
	}

	username := extractClaim(data, s.Attributes.Username)
	if username == "" {
		return nil, fmt.Errorf("username claim %q is empty in access token", s.Attributes.Username)
	}

	return &CallbackOutput{
		Username: username,
		Nickname: extractClaim(data, s.Attributes.Nickname),
		Phone:    extractClaim(data, s.Attributes.Phone),
		Email:    extractClaim(data, s.Attributes.Email),
	}, nil
}

func extractClaim(data map[string]interface{}, key string) string {
	if value, ok := data[key]; ok {
		if strValue, ok := value.(string); ok {
			return strValue
		}
	}
	return ""
}
