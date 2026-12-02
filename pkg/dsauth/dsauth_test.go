package dsauth

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/policy"
	"github.com/aws/aws-sdk-go-v2/aws"
	v4 "github.com/aws/aws-sdk-go-v2/aws/signer/v4"
)

// verifySigV4 re-signs the received request with the given credentials and
// compares the signature, restricted to the headers the client signed.
func verifySigV4(t *testing.T, r *http.Request, body []byte, creds aws.Credentials, region, service string) {
	t.Helper()
	authz := r.Header.Get("Authorization")
	wantScope := fmt.Sprintf("Credential=%s/", creds.AccessKeyID)
	if !strings.HasPrefix(authz, "AWS4-HMAC-SHA256 ") || !strings.Contains(authz, wantScope) {
		t.Fatalf("unexpected Authorization: %q", authz)
	}
	if !strings.Contains(authz, "/"+region+"/"+service+"/aws4_request") {
		t.Fatalf("credential scope missing region/service: %q", authz)
	}

	sum := sha256.Sum256(body)
	hash := hex.EncodeToString(sum[:])
	if got := r.Header.Get("X-Amz-Content-Sha256"); got != hash {
		t.Fatalf("X-Amz-Content-Sha256 = %q, want %q", got, hash)
	}

	signed := map[string]bool{}
	for _, part := range strings.Split(authz, ", ") {
		if strings.HasPrefix(part, "SignedHeaders=") {
			for _, h := range strings.Split(strings.TrimPrefix(part, "SignedHeaders="), ";") {
				signed[h] = true
			}
		}
	}

	ts, err := time.Parse("20060102T150405Z", r.Header.Get("X-Amz-Date"))
	if err != nil {
		t.Fatalf("bad X-Amz-Date: %v", err)
	}

	cp := r.Clone(context.Background())
	cp.URL.Scheme = "http"
	cp.URL.Host = r.Host
	cp.Header = http.Header{}
	for k, v := range r.Header {
		if signed[strings.ToLower(k)] && k != "Authorization" {
			cp.Header[k] = v
		}
	}
	cp.Header.Del("X-Amz-Date")
	cp.Header.Del("X-Amz-Security-Token")
	if err := v4.NewSigner().SignHTTP(context.Background(), creds, cp, hash, service, region, ts); err != nil {
		t.Fatal(err)
	}
	if cp.URL.RawQuery != r.URL.RawQuery {
		t.Fatalf("wire RawQuery does not match signed canonical query\n wire: %q\n want: %q", r.URL.RawQuery, cp.URL.RawQuery)
	}
	if cp.Header.Get("Authorization") != authz {
		t.Fatalf("signature mismatch\n got: %s\nwant: %s", authz, cp.Header.Get("Authorization"))
	}
}

func TestSigV4StaticKeysGetAndPost(t *testing.T) {
	creds := aws.Credentials{AccessKeyID: "AKIDEXAMPLE", SecretAccessKey: "secret"}
	var hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		body, _ := io.ReadAll(r.Body)
		verifySigV4(t, r, body, creds, "us-west-2", "aps")
		if r.Method == http.MethodPost && string(body) != "query=up&time=1" {
			t.Fatalf("body not forwarded intact: %q", body)
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	rt, err := Wrap(http.DefaultTransport, Config{Type: TypeSigV4, SigV4: &SigV4Config{
		Region: "us-west-2", CredentialType: AWSCredentialKeys, AccessKey: creds.AccessKeyID, SecretKey: creds.SecretAccessKey,
	}})
	if err != nil {
		t.Fatal(err)
	}
	cli := &http.Client{Transport: rt}

	req, _ := http.NewRequest(http.MethodGet, srv.URL+"/api/v1/query?query=up%7Bjob%3D%22a%22%7D", nil)
	req.Header.Set("Authorization", "Basic should-be-dropped")
	resp, err := cli.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if req.Header.Get("Authorization") != "Basic should-be-dropped" {
		t.Fatal("caller request was mutated")
	}

	// io.MultiReader hides the length, like the datasource proxy's body.
	req, _ = http.NewRequest(http.MethodPost, srv.URL+"/api/v1/query", io.MultiReader(strings.NewReader("query=up&time=1")))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err = cli.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()

	if atomic.LoadInt32(&hits) != 2 {
		t.Fatalf("hits = %d", hits)
	}
}

func TestSigV4BodyTooLarge(t *testing.T) {
	rt, err := Wrap(http.DefaultTransport, Config{Type: TypeSigV4, SigV4: &SigV4Config{
		Region: "us-east-1", CredentialType: AWSCredentialKeys, AccessKey: "a", SecretKey: "b",
	}})
	if err != nil {
		t.Fatal(err)
	}
	req, _ := http.NewRequest(http.MethodPost, "http://127.0.0.1:1/", strings.NewReader(strings.Repeat("x", maxSignedBody+1)))
	if _, err := rt.RoundTrip(req); err == nil || !strings.Contains(err.Error(), "too large") {
		t.Fatalf("expected too large error, got %v", err)
	}
}

func TestSigV4ChunkedBodyClearsTransferEncoding(t *testing.T) {
	creds := aws.Credentials{AccessKeyID: "AKIDEXAMPLE", SecretAccessKey: "secret"}
	payload := "query=up&time=1"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if len(r.TransferEncoding) != 0 {
			t.Fatalf("expected fixed-length body without chunked TransferEncoding, got %v", r.TransferEncoding)
		}
		if got := r.Header.Get("Content-Length"); got != strconv.Itoa(len(payload)) {
			t.Fatalf("Content-Length header = %q, want %d", got, len(payload))
		}
		verifySigV4(t, r, body, creds, "us-west-2", "aps")
		if string(body) != payload {
			t.Fatalf("body = %q, want %q", body, payload)
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	rt, err := Wrap(http.DefaultTransport, Config{Type: TypeSigV4, SigV4: &SigV4Config{
		Region: "us-west-2", CredentialType: AWSCredentialKeys, AccessKey: creds.AccessKeyID, SecretKey: creds.SecretAccessKey,
	}})
	if err != nil {
		t.Fatal(err)
	}
	req, _ := http.NewRequest(http.MethodPost, srv.URL+"/api/v1/query", io.MultiReader(strings.NewReader(payload)))
	req.TransferEncoding = []string{"chunked"}
	req.ContentLength = -1
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	resp, err := (&http.Client{Transport: rt}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if len(req.TransferEncoding) != 1 || req.TransferEncoding[0] != "chunked" {
		t.Fatalf("caller request TransferEncoding was mutated: %v", req.TransferEncoding)
	}
}

func TestSigV4EmptyNonNilPostBodyAvoidsChunkedEncoding(t *testing.T) {
	creds := aws.Credentials{AccessKeyID: "AKIDEXAMPLE", SecretAccessKey: "secret"}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if len(r.TransferEncoding) != 0 {
			t.Fatalf("expected fixed-length empty body without chunked TransferEncoding, got %v", r.TransferEncoding)
		}
		if r.ContentLength != 0 {
			t.Fatalf("ContentLength = %d, want 0", r.ContentLength)
		}
		if len(body) != 0 {
			t.Fatalf("body = %q, want empty", body)
		}
		verifySigV4(t, r, nil, creds, "us-west-2", "aoss")
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	rt, err := Wrap(http.DefaultTransport, Config{Type: TypeSigV4, SigV4: &SigV4Config{
		Region: "us-west-2", Service: "aoss", CredentialType: AWSCredentialKeys,
		AccessKey: creds.AccessKeyID, SecretKey: creds.SecretAccessKey,
	}})
	if err != nil {
		t.Fatal(err)
	}
	// Mirrors dsProxy's logProxyAccess, which wraps even an empty POST body in io.MultiReader.
	req, _ := http.NewRequest(http.MethodPost, srv.URL+"/_refresh", io.NopCloser(io.MultiReader(bytes.NewReader(nil), http.NoBody)))
	req.ContentLength = 0

	resp, err := (&http.Client{Transport: rt}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
}

const assumeRoleResponse = `<AssumeRoleResponse xmlns="https://sts.amazonaws.com/doc/2011-06-15/">
  <AssumeRoleResult>
    <Credentials>
      <AccessKeyId>ASIATEMP</AccessKeyId>
      <SecretAccessKey>tempsecret</SecretAccessKey>
      <SessionToken>temptoken</SessionToken>
      <Expiration>%s</Expiration>
    </Credentials>
    <AssumedRoleUser><Arn>arn:aws:sts::123456789012:assumed-role/q/n9e</Arn><AssumedRoleId>AROA:n9e</AssumedRoleId></AssumedRoleUser>
  </AssumeRoleResult>
  <ResponseMetadata><RequestId>1</RequestId></ResponseMetadata>
</AssumeRoleResponse>`

func TestSigV4AssumeRoleWithExternalID(t *testing.T) {
	var stsCalls int32
	stsSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&stsCalls, 1)
		_ = r.ParseForm()
		if r.Form.Get("Action") != "AssumeRole" || r.Form.Get("RoleArn") != "arn:aws:iam::123456789012:role/q" ||
			r.Form.Get("ExternalId") != "ext-1" || r.Form.Get("RoleSessionName") != roleSessionName {
			t.Errorf("unexpected sts form: %v", r.Form)
		}
		// the base credentials sign the STS call
		if !strings.Contains(r.Header.Get("Authorization"), "Credential=AKIDBASE/") {
			t.Errorf("sts call not signed by base keys: %q", r.Header.Get("Authorization"))
		}
		w.Header().Set("Content-Type", "text/xml")
		fmt.Fprintf(w, assumeRoleResponse, time.Now().Add(time.Hour).UTC().Format(time.RFC3339))
	}))
	defer stsSrv.Close()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Amz-Security-Token") != "temptoken" {
			t.Errorf("missing session token")
		}
		verifySigV4(t, r, nil, aws.Credentials{AccessKeyID: "ASIATEMP", SecretAccessKey: "tempsecret", SessionToken: "temptoken"}, "eu-west-1", "es")
	}))
	defer srv.Close()

	rt, err := Wrap(http.DefaultTransport, Config{Type: TypeSigV4, SigV4: &SigV4Config{
		Region: "eu-west-1", Service: "es", CredentialType: AWSCredentialKeys, AccessKey: "AKIDBASE", SecretKey: "base",
		RoleArn: "arn:aws:iam::123456789012:role/q", ExternalId: "ext-1", StsEndpoint: stsSrv.URL,
	}})
	if err != nil {
		t.Fatal(err)
	}
	cli := &http.Client{Transport: rt}
	for i := 0; i < 2; i++ {
		resp, err := cli.Get(srv.URL + "/_search")
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
	}
	if atomic.LoadInt32(&stsCalls) != 1 {
		t.Fatalf("assumed role credentials should be cached, sts calls = %d", stsCalls)
	}
}

func TestSigV4AssumeRoleFailureIsClassified(t *testing.T) {
	stsSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		fmt.Fprint(w, `<ErrorResponse><Error><Type>Sender</Type><Code>AccessDenied</Code><Message>not authorized</Message></Error><RequestId>1</RequestId></ErrorResponse>`)
	}))
	defer stsSrv.Close()

	rt, err := Wrap(http.DefaultTransport, Config{Type: TypeSigV4, SigV4: &SigV4Config{
		Region: "us-east-1", CredentialType: AWSCredentialKeys, AccessKey: "a", SecretKey: "b",
		RoleArn: "arn:aws:iam::1:role/x", StsEndpoint: stsSrv.URL,
	}})
	if err != nil {
		t.Fatal(err)
	}
	req, _ := http.NewRequest(http.MethodGet, "http://127.0.0.1:1/", nil)
	_, err = rt.RoundTrip(req)
	if CodeOf(err) != CodeAssumeRoleFailed {
		t.Fatalf("code = %q, err = %v", CodeOf(err), err)
	}
}

func TestOAuth2ClientCredentials(t *testing.T) {
	var tokenCalls int32
	tokenSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&tokenCalls, 1)
		_ = r.ParseForm()
		user, pass, _ := r.BasicAuth()
		if r.Form.Get("grant_type") != "client_credentials" || r.Form.Get("audience") != "mimir" ||
			r.Form.Get("scope") != "read write" || user != "cid" || pass != "csecret" {
			t.Errorf("unexpected token request: form=%v user=%s", r.Form, user)
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"access_token":"tok-1","token_type":"bearer","expires_in":3600}`)
	}))
	defer tokenSrv.Close()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer tok-1" {
			t.Errorf("Authorization = %q", r.Header.Get("Authorization"))
		}
	}))
	defer srv.Close()

	rt, err := Wrap(nil, Config{Type: TypeOAuth2, OAuth2: &OAuth2Config{
		ClientId: "cid", ClientSecret: "csecret", TokenURL: tokenSrv.URL, Scopes: []string{"read", "write"},
		EndpointParams: map[string]string{"audience": "mimir"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	cli := &http.Client{Transport: rt}
	for i := 0; i < 3; i++ {
		resp, err := cli.Get(srv.URL)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
	}
	if atomic.LoadInt32(&tokenCalls) != 1 {
		t.Fatalf("token should be cached, calls = %d", tokenCalls)
	}
}

func TestOAuth2TokenFailureIsClassified(t *testing.T) {
	tokenSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		fmt.Fprint(w, `{"error":"invalid_client"}`)
	}))
	defer tokenSrv.Close()

	rt, err := Wrap(nil, Config{Type: TypeOAuth2, OAuth2: &OAuth2Config{ClientId: "c", ClientSecret: "s", TokenURL: tokenSrv.URL}})
	if err != nil {
		t.Fatal(err)
	}
	req, _ := http.NewRequest(http.MethodGet, "http://127.0.0.1:1/", nil)
	if _, err := rt.RoundTrip(req); CodeOf(err) != CodeTokenFailed {
		t.Fatalf("code = %q, err = %v", CodeOf(err), err)
	}
}

func TestOAuth2TokenFetchRespectsRequestTimeout(t *testing.T) {
	canceled := make(chan struct{}, 2)
	tokenSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Drain the POST body so Go's HTTP/1.1 server starts backgroundRead
		// and detects client disconnect via r.Context().Done().
		_, _ = io.Copy(io.Discard, r.Body)
		<-r.Context().Done()
		select {
		case canceled <- struct{}{}:
		default:
		}
	}))
	defer tokenSrv.Close()

	rt, err := Wrap(nil, Config{Type: TypeOAuth2, OAuth2: &OAuth2Config{
		ClientId: "c", ClientSecret: "s", TokenURL: tokenSrv.URL,
	}})
	if err != nil {
		t.Fatal(err)
	}

	// Context timeout preserves *dsauth.Error and cancels the upstream token call.
	ctx, cancel := context.WithTimeout(context.Background(), 80*time.Millisecond)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "http://127.0.0.1:1/", nil)
	start := time.Now()
	_, err = (&http.Client{Transport: rt}).Do(req)
	if err == nil {
		t.Fatal("expected timeout error")
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("token fetch ignored request context timeout, took %v", elapsed)
	}
	if CodeOf(err) != CodeTokenFailed || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("code = %q, err = %v", CodeOf(err), err)
	}
	select {
	case <-canceled:
	case <-time.After(2 * time.Second):
		t.Fatal("upstream token request was not canceled after context timeout")
	}

	// http.Client.Timeout also aborts promptly and cancels the upstream token call.
	start = time.Now()
	_, err = (&http.Client{Transport: rt, Timeout: 80 * time.Millisecond}).Get("http://127.0.0.1:1/")
	if err == nil {
		t.Fatal("expected client timeout error")
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("token fetch ignored client timeout, took %v", elapsed)
	}
	select {
	case <-canceled:
	case <-time.After(2 * time.Second):
		t.Fatal("upstream token request was not canceled after client timeout")
	}
}

type blockingAzureCred struct {
	calls    int32
	started  chan struct{}
	canceled chan struct{}
	release  chan struct{}
}

func (b *blockingAzureCred) GetToken(ctx context.Context, _ policy.TokenRequestOptions) (azcore.AccessToken, error) {
	atomic.AddInt32(&b.calls, 1)
	select {
	case b.started <- struct{}{}:
	default:
	}
	select {
	case <-b.release:
		return azcore.AccessToken{Token: "aad-token", ExpiresOn: time.Now().Add(time.Hour)}, nil
	case <-ctx.Done():
		select {
		case b.canceled <- struct{}{}:
		default:
		}
		return azcore.AccessToken{}, ctx.Err()
	}
}

func TestAzureTokenFetchRespectsContextAndSharesConcurrentRefresh(t *testing.T) {
	// Sole waiter cancels -> returns promptly and cancels upstream GetToken.
	soleCred := &blockingAzureCred{
		started:  make(chan struct{}, 1),
		canceled: make(chan struct{}, 1),
		release:  make(chan struct{}),
	}
	soleRT := newTokenRoundTripperWithCode(http.DefaultTransport, &azureTokenSource{
		cred: soleCred, scope: AzureDefaultScope(AzurePublic),
	}, CodeNoCredentials)

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Millisecond)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "http://127.0.0.1:1/", nil)
	start := time.Now()
	_, err := soleRT.RoundTrip(req)
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("azure token fetch ignored request context, took %v", elapsed)
	}
	if CodeOf(err) != CodeNoCredentials || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("unexpected error: code=%q err=%v", CodeOf(err), err)
	}
	select {
	case <-soleCred.canceled:
	case <-time.After(2 * time.Second):
		t.Fatal("upstream Azure GetToken was not canceled after sole caller timed out")
	}

	// Two concurrent callers share one refresh: canceling the first must not abort the second.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer aad-token" {
			t.Errorf("Authorization = %q", r.Header.Get("Authorization"))
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	sharedCred := &blockingAzureCred{
		started:  make(chan struct{}, 1),
		canceled: make(chan struct{}, 1),
		release:  make(chan struct{}),
	}
	sharedRT := newTokenRoundTripperWithCode(http.DefaultTransport, &azureTokenSource{
		cred: sharedCred, scope: AzureDefaultScope(AzurePublic),
	}, CodeNoCredentials)

	ctx1, cancel1 := context.WithCancel(context.Background())
	err1Ch := make(chan error, 1)
	go func() {
		r, _ := http.NewRequestWithContext(ctx1, http.MethodGet, srv.URL, nil)
		_, e := sharedRT.RoundTrip(r)
		err1Ch <- e
	}()
	<-sharedCred.started

	err2Ch := make(chan error, 1)
	go func() {
		r, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, srv.URL, nil)
		resp, e := sharedRT.RoundTrip(r)
		if resp != nil {
			resp.Body.Close()
		}
		err2Ch <- e
	}()

	deadline := time.Now().Add(2 * time.Second)
	for {
		sharedRT.mu.Lock()
		waiters := 0
		if sharedRT.inFlight != nil {
			waiters = sharedRT.inFlight.waiters
		}
		sharedRT.mu.Unlock()
		if waiters == 2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("second caller did not attach to in-flight refresh")
		}
		time.Sleep(5 * time.Millisecond)
	}

	cancel1()
	if err1 := <-err1Ch; !errors.Is(err1, context.Canceled) {
		t.Fatalf("caller 1 err = %v, want context.Canceled", err1)
	}
	select {
	case <-sharedCred.canceled:
		t.Fatal("shared refresh must not be canceled while another caller is still waiting")
	default:
	}

	close(sharedCred.release)
	if err2 := <-err2Ch; err2 != nil {
		t.Fatalf("caller 2 failed: %v", err2)
	}
	if calls := atomic.LoadInt32(&sharedCred.calls); calls != 1 {
		t.Fatalf("GetToken calls = %d, want 1", calls)
	}
}

type fakeAzureCred struct {
	calls  int32
	scopes []string
}

func (f *fakeAzureCred) GetToken(_ context.Context, o policy.TokenRequestOptions) (azcore.AccessToken, error) {
	atomic.AddInt32(&f.calls, 1)
	f.scopes = o.Scopes
	return azcore.AccessToken{Token: "aad-token", ExpiresOn: time.Now().Add(time.Hour)}, nil
}

func TestAzureTokenSource(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer aad-token" {
			t.Errorf("Authorization = %q", r.Header.Get("Authorization"))
		}
	}))
	defer srv.Close()

	cred := &fakeAzureCred{}
	rt := newTokenRoundTripper(http.DefaultTransport, &azureTokenSource{cred: cred, scope: AzureDefaultScope(AzurePublic)})
	cli := &http.Client{Transport: rt}
	for i := 0; i < 2; i++ {
		resp, err := cli.Get(srv.URL)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
	}
	if cred.calls != 1 {
		t.Fatalf("token should be cached, calls = %d", cred.calls)
	}
	if len(cred.scopes) != 1 || cred.scopes[0] != "https://prometheus.monitor.azure.com/.default" {
		t.Fatalf("scopes = %v", cred.scopes)
	}
}

func TestAzureCredentialConstruction(t *testing.T) {
	for _, c := range []AzureConfig{
		{Cloud: AzurePublic, CredentialType: AzureCredentialClientSecret, TenantId: "t", ClientId: "c", ClientSecret: "s"},
		{Cloud: AzureChina, CredentialType: AzureCredentialManagedIdentity},
		{Cloud: AzureGovernment, CredentialType: AzureCredentialManagedIdentity, ClientId: "uami"},
	} {
		if _, err := Wrap(nil, Config{Type: TypeAzure, Azure: &c}); err != nil {
			t.Fatalf("%+v: %v", c, err)
		}
	}
}

type failingAzureCred struct{}

func (failingAzureCred) GetToken(context.Context, policy.TokenRequestOptions) (azcore.AccessToken, error) {
	return azcore.AccessToken{}, errors.New("imds unavailable")
}

func TestAzureAmbientCredentialErrorsClassifiedAsNoCredentials(t *testing.T) {
	for _, env := range []string{"AZURE_CLIENT_ID", "AZURE_TENANT_ID", "AZURE_FEDERATED_TOKEN_FILE"} {
		if prev, ok := os.LookupEnv(env); ok {
			t.Cleanup(func() { _ = os.Setenv(env, prev) })
		} else {
			t.Cleanup(func() { _ = os.Unsetenv(env) })
		}
		_ = os.Unsetenv(env)
	}

	_, err := Wrap(nil, Config{Type: TypeAzure, Azure: &AzureConfig{
		Cloud: AzurePublic, CredentialType: AzureCredentialWorkloadIdentity,
	}})
	if CodeOf(err) != CodeNoCredentials {
		t.Fatalf("workload identity missing env code = %q, err = %v", CodeOf(err), err)
	}

	// Managed identity fails during GetToken when IMDS is unreachable.
	rt := newTokenRoundTripperWithCode(http.DefaultTransport, &azureTokenSource{
		cred: failingAzureCred{}, scope: AzureDefaultScope(AzurePublic),
	}, CodeNoCredentials)
	req, _ := http.NewRequest(http.MethodGet, "http://127.0.0.1:1/", nil)
	if _, err := rt.RoundTrip(req); CodeOf(err) != CodeNoCredentials {
		t.Fatalf("managed identity error code = %q, err = %v", CodeOf(err), err)
	}
}

func TestValidateAndPolicy(t *testing.T) {
	defer SetPolicy(Policy{})

	sig := func(s SigV4Config) Config { return Config{Type: TypeSigV4, SigV4: &s} }
	cases := []struct {
		name   string
		policy Policy
		cfg    Config
		ok     bool
	}{
		{"legacy empty", Policy{}, Config{}, true},
		{"unknown type", Policy{}, Config{Type: "kerberos"}, false},
		{"sigv4 default chain", Policy{}, sig(SigV4Config{Region: "us-east-1"}), true},
		{"sigv4 missing region", Policy{}, sig(SigV4Config{}), false},
		{"sigv4 keys missing secret", Policy{}, sig(SigV4Config{Region: "r", CredentialType: AWSCredentialKeys, AccessKey: "a"}), false},
		{"sigv4 service not allowed", Policy{}, sig(SigV4Config{Region: "r", Service: "s3"}), false},
		{"sigv4 service allowed by policy", Policy{SigV4AllowedServices: []string{"s3"}}, sig(SigV4Config{Region: "r", Service: "s3"}), true},
		{"ambient disabled", Policy{DisableAmbientCredentials: true}, sig(SigV4Config{Region: "r"}), false},
		{"ambient disabled keys ok", Policy{DisableAmbientCredentials: true}, sig(SigV4Config{Region: "r", CredentialType: AWSCredentialKeys, AccessKey: "a", SecretKey: "b"}), true},
		{"assume role disabled", Policy{DisableAssumeRole: true}, sig(SigV4Config{Region: "r", RoleArn: "arn:aws:iam::1:role/x"}), false},
		{"bad role arn", Policy{}, sig(SigV4Config{Region: "r", RoleArn: "role/x"}), false},
		{"oauth2 ok", Policy{}, Config{Type: TypeOAuth2, OAuth2: &OAuth2Config{ClientId: "c", ClientSecret: "s", TokenURL: "https://idp/token"}}, true},
		{"oauth2 bad url", Policy{}, Config{Type: TypeOAuth2, OAuth2: &OAuth2Config{ClientId: "c", ClientSecret: "s", TokenURL: "idp/token"}}, false},
		{"azure secret missing", Policy{}, Config{Type: TypeAzure, Azure: &AzureConfig{TenantId: "t"}}, false},
		{"azure mi", Policy{}, Config{Type: TypeAzure, Azure: &AzureConfig{CredentialType: AzureCredentialManagedIdentity}}, true},
		{"azure mi ambient disabled", Policy{DisableAmbientCredentials: true}, Config{Type: TypeAzure, Azure: &AzureConfig{CredentialType: AzureCredentialWorkloadIdentity}}, false},
		{"azure unknown cloud", Policy{}, Config{Type: TypeAzure, Azure: &AzureConfig{Cloud: "Mars", CredentialType: AzureCredentialManagedIdentity}}, false},
	}
	for _, tc := range cases {
		SetPolicy(tc.policy)
		err := Validate(tc.cfg)
		if (err == nil) != tc.ok {
			t.Errorf("%s: err = %v", tc.name, err)
		}
	}

	// Wrap re-checks the policy so tightening it stops existing datasources.
	SetPolicy(Policy{DisableAmbientCredentials: true})
	if _, err := Wrap(nil, sig(SigV4Config{Region: "r"})); err == nil {
		t.Fatal("Wrap should enforce policy")
	}

	// Wrap must also reject unknown auth types instead of silently falling back to base.
	SetPolicy(Policy{})
	for _, typ := range []string{"kerberos", "azuread", "oauth"} {
		if _, err := Wrap(nil, Config{Type: typ}); err == nil || !strings.Contains(err.Error(), "unknown auth type") {
			t.Fatalf("Wrap(%q) err = %v, want unknown auth type", typ, err)
		}
	}
}

func TestNormalizeDropsUnrelatedSecrets(t *testing.T) {
	c := Config{
		Type:   TypeSigV4,
		SigV4:  &SigV4Config{Region: "r", AccessKey: "leftover", SecretKey: "leftover"},
		OAuth2: &OAuth2Config{ClientSecret: "leftover"},
	}.Normalize()
	if c.OAuth2 != nil || c.SigV4.AccessKey != "" || c.SigV4.Service != "aps" || c.SigV4.CredentialType != AWSCredentialDefault {
		t.Fatalf("normalize = %+v / %+v", c, c.SigV4)
	}
	if !c.Equal(Config{Type: TypeSigV4, SigV4: &SigV4Config{Region: "r", Service: "aps", CredentialType: AWSCredentialDefault}, Azure: &AzureConfig{}}) {
		t.Fatal("Equal should ignore sub-configs of other types")
	}
}

func TestStatusCode(t *testing.T) {
	cloud := Config{Type: TypeOAuth2, OAuth2: &OAuth2Config{}}
	if StatusCode(cloud, 403) != CodeAccessDenied || StatusCode(cloud, 500) != "" || StatusCode(Config{}, 403) != "" {
		t.Fatal("unexpected classification")
	}
}

func TestSigV4ReverseProxyExcludesVolatileHeadersAndStaleToken(t *testing.T) {
	creds := aws.Credentials{AccessKeyID: "AKIDEXAMPLE", SecretAccessKey: "secret"}
	payload := "query=up"
	var upstreamHits int32

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&upstreamHits, 1)
		body, _ := io.ReadAll(r.Body)

		if got := r.Header.Get("X-Amz-Security-Token"); got != "" {
			t.Errorf("stale X-Amz-Security-Token was not cleared: %q", got)
		}
		if got := r.Header.Get("X-Scope-OrgID"); got != "tenant-a" {
			t.Errorf("custom header X-Scope-OrgID was dropped: %q", got)
		}

		authz := r.Header.Get("Authorization")
		for _, forbidden := range []string{"x-forwarded-for", "x-forwarded-proto", "x-forwarded-host", "accept-encoding", "cookie", "x-scope-orgid"} {
			if strings.Contains(authz, forbidden) {
				t.Errorf("SignedHeaders must not include %q: %s", forbidden, authz)
			}
		}

		// Simulate an intermediate ALB/edge proxy mutating volatile headers
		// before AWS SigV4 verification.
		r.Header.Set("X-Forwarded-For", r.Header.Get("X-Forwarded-For")+", 52.0.0.1")
		r.Header.Set("X-Forwarded-Proto", "https")
		r.Header.Set("Accept-Encoding", "identity")
		verifySigV4(t, r, body, creds, "us-west-2", "aps")
		w.WriteHeader(http.StatusOK)
	}))
	defer upstream.Close()

	rt, err := Wrap(http.DefaultTransport, Config{Type: TypeSigV4, SigV4: &SigV4Config{
		Region: "us-west-2", Service: "aps", CredentialType: AWSCredentialKeys,
		AccessKey: creds.AccessKeyID, SecretKey: creds.SecretAccessKey,
	}})
	if err != nil {
		t.Fatal(err)
	}

	target, err := url.Parse(upstream.URL)
	if err != nil {
		t.Fatal(err)
	}
	proxy := httputil.NewSingleHostReverseProxy(target)
	proxy.Transport = rt
	proxySrv := httptest.NewServer(proxy)
	defer proxySrv.Close()

	req, _ := http.NewRequest(http.MethodPost, proxySrv.URL+"/api/v1/query", strings.NewReader(payload))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Authorization", "Bearer n9e-session")
	req.Header.Set("X-Amz-Security-Token", "stale-client-token")
	req.Header.Set("X-Amz-Date", "20200101T000000Z")
	req.Header.Set("X-Forwarded-For", "10.0.0.1")
	req.Header.Set("X-Forwarded-Proto", "http")
	req.Header.Set("X-Forwarded-Host", "n9e.internal")
	req.Header.Set("Accept-Encoding", "gzip, deflate")
	req.Header.Set("Cookie", "session=abc")
	req.Header.Set("X-Scope-OrgID", "tenant-a")

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("proxy status = %d, want 200", resp.StatusCode)
	}
	if atomic.LoadInt32(&upstreamHits) != 1 {
		t.Fatalf("upstreamHits = %d, want 1", upstreamHits)
	}
}

func newSelfSignedTLSServer(t *testing.T, dnsNames []string, ips []net.IP, h http.Handler) (*httptest.Server, *x509.Certificate) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "test-idp"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		IsCA:                  true,
		DNSNames:              dnsNames,
		IPAddresses:           ips,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewUnstartedServer(h)
	srv.TLS = &tls.Config{
		Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}},
	}
	srv.StartTLS()
	t.Cleanup(srv.Close)
	return srv, cert
}

func TestOAuth2TokenTransportClearsServerNameAndEnforcesCA(t *testing.T) {
	tokenHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"access_token":"tls-tok","token_type":"bearer","expires_in":3600}`)
	})
	tokenSrv, trustedCert := newSelfSignedTLSServer(t, nil, []net.IP{net.ParseIP("127.0.0.1")}, tokenHandler)
	untrustedSrv, _ := newSelfSignedTLSServer(t, nil, []net.IP{net.ParseIP("127.0.0.1")}, tokenHandler)
	wrongHostSrv, wrongHostCert := newSelfSignedTLSServer(t, []string{"other.internal"}, nil, tokenHandler)

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer tls-tok" {
			t.Errorf("Authorization = %q, want Bearer tls-tok", got)
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer upstream.Close()

	roots := x509.NewCertPool()
	roots.AddCert(trustedCert)
	roots.AddCert(wrongHostCert)

	// Datasource transport pins ServerName to an internal datasource host that
	// does not match tokenSrv's 127.0.0.1 certificate.
	base := &http.Transport{
		TLSClientConfig: &tls.Config{
			RootCAs:    roots,
			ServerName: "datasource.internal",
		},
	}

	rt, err := Wrap(base, Config{Type: TypeOAuth2, OAuth2: &OAuth2Config{
		ClientId: "cid", ClientSecret: "csecret", TokenURL: tokenSrv.URL,
	}})
	if err != nil {
		t.Fatal(err)
	}
	defer closeIdle(rt)

	resp, err := (&http.Client{Transport: rt}).Get(upstream.URL)
	if err != nil {
		t.Fatalf("OAuth2 token request with custom ServerName/CA failed: %v", err)
	}
	resp.Body.Close()
	if base.TLSClientConfig.ServerName != "datasource.internal" {
		t.Fatalf("base transport TLSClientConfig.ServerName was mutated: %q", base.TLSClientConfig.ServerName)
	}

	// An IdP certificate signed by neither the custom CA nor system roots must still be rejected.
	badRT, err := Wrap(base, Config{Type: TypeOAuth2, OAuth2: &OAuth2Config{
		ClientId: "cid", ClientSecret: "csecret", TokenURL: untrustedSrv.URL,
	}})
	if err != nil {
		t.Fatal(err)
	}
	defer closeIdle(badRT)

	_, err = (&http.Client{Transport: badRT}).Get(upstream.URL)
	if CodeOf(err) != CodeTokenFailed {
		t.Fatalf("expected CodeTokenFailed for untrusted token server cert, got code=%q err=%v", CodeOf(err), err)
	}

	// Even when the cert is trusted by customRoots, a SAN mismatch against the
	// IP literal TokenURL must still be rejected.
	wrongHostRT, err := Wrap(base, Config{Type: TypeOAuth2, OAuth2: &OAuth2Config{
		ClientId: "cid", ClientSecret: "csecret", TokenURL: wrongHostSrv.URL,
	}})
	if err != nil {
		t.Fatal(err)
	}
	defer closeIdle(wrongHostRT)

	_, err = (&http.Client{Transport: wrongHostRT}).Get(upstream.URL)
	var hostErr x509.HostnameError
	if CodeOf(err) != CodeTokenFailed || !errors.As(err, &hostErr) {
		t.Fatalf("expected CodeTokenFailed with x509.HostnameError for SAN mismatch, got code=%q err=%v", CodeOf(err), err)
	}
}

func TestSigV4QueryEncodingMatchesSignedCanonicalQuery(t *testing.T) {
	creds := aws.Credentials{AccessKeyID: "AKIDEXAMPLE", SecretAccessKey: "secret"}
	var gotRawQuery, gotQuery string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotRawQuery = r.URL.RawQuery
		gotQuery = r.URL.Query().Get("query")
		if strings.Contains(r.URL.RawQuery, "+") {
			t.Errorf("wire RawQuery must not contain unescaped '+' (AWS canonicalizes '+' as %%2B): %q", r.URL.RawQuery)
		}
		verifySigV4(t, r, nil, creds, "us-west-2", "aps")
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	rt, err := Wrap(http.DefaultTransport, Config{Type: TypeSigV4, SigV4: &SigV4Config{
		Region: "us-west-2", Service: "aps", CredentialType: AWSCredentialKeys,
		AccessKey: creds.AccessKeyID, SecretKey: creds.SecretAccessKey,
	}})
	if err != nil {
		t.Fatal(err)
	}

	// Mirrors url.Values.Encode() in dskit/loki, pkg/prom and browser URLSearchParams:
	// spaces become '+', repeated keys may be unsorted, and flags like ?v have no '='.
	params := url.Values{}
	params.Add("query", `sum by (job) (up + 1)`)
	params.Add("match[]", "b")
	params.Add("match[]", "a")
	origRaw := params.Encode() + "&v"

	req, err := http.NewRequest(http.MethodGet, srv.URL+"/api/v1/query?"+origRaw, nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := (&http.Client{Transport: rt}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()

	if req.URL.RawQuery != origRaw {
		t.Fatalf("caller request URL.RawQuery was mutated: got %q, want %q", req.URL.RawQuery, origRaw)
	}
	wantRaw := "match%5B%5D=a&match%5B%5D=b&query=sum%20by%20%28job%29%20%28up%20%2B%201%29&v="
	if gotRawQuery != wantRaw {
		t.Fatalf("wire RawQuery = %q, want %q", gotRawQuery, wantRaw)
	}
	if gotQuery != `sum by (job) (up + 1)` {
		t.Fatalf("decoded query = %q", gotQuery)
	}
}

func TestSigV4StaticKeysIsolatedFromHostAWSConfigAndDefaultErrorsClassified(t *testing.T) {
	badCfg := filepath.Join(t.TempDir(), "broken-aws-config")
	if err := os.WriteFile(badCfg, []byte("[invalid ini without closing bracket\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("AWS_CONFIG_FILE", badCfg)
	t.Setenv("AWS_PROFILE", "missing-profile")

	// Static keys must ignore broken host AWS config/profile, with or without AssumeRole.
	for _, role := range []string{"", "arn:aws:iam::123456789012:role/query"} {
		_, err := Wrap(http.DefaultTransport, Config{Type: TypeSigV4, SigV4: &SigV4Config{
			Region: "us-east-1", CredentialType: AWSCredentialKeys, AccessKey: "AKID", SecretKey: "secret",
			RoleArn: role,
		}})
		if err != nil {
			t.Fatalf("static keys (role=%q) failed under broken host AWS config: %v", role, err)
		}
	}

	// Default chain load failures must be classified as CodeNoCredentials so
	// DatasourceCheck explains them and dscache evicts stale clients.
	_, err := Wrap(http.DefaultTransport, Config{Type: TypeSigV4, SigV4: &SigV4Config{
		Region: "us-east-1", CredentialType: AWSCredentialDefault,
	}})
	if CodeOf(err) != CodeNoCredentials {
		t.Fatalf("default chain config load error code = %q, err = %v", CodeOf(err), err)
	}
}
