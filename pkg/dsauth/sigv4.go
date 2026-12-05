package dsauth

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	v4 "github.com/aws/aws-sdk-go-v2/aws/signer/v4"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/credentials/stscreds"
	"github.com/aws/aws-sdk-go-v2/service/sts"
)

// maxSignedBody caps how much of a request body is buffered for hashing. SigV4
// needs the payload hash up front, so the body cannot be streamed; the cap
// keeps the datasource proxy from being used to pin large bodies in memory.
const maxSignedBody = 10 << 20

const roleSessionName = "n9e"

// emptyPayloadHash is hex(sha256("")).
const emptyPayloadHash = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"

type sigV4RoundTripper struct {
	base    http.RoundTripper
	creds   aws.CredentialsProvider
	signer  *v4.Signer
	region  string
	service string
	roleArn string
	now     func() time.Time
}

func newSigV4RoundTripper(base http.RoundTripper, c SigV4Config) (http.RoundTripper, error) {
	creds, err := NewAWSCredentialsProvider(context.Background(), c)
	if err != nil {
		return nil, newError(CodeNoCredentials, err)
	}
	return &sigV4RoundTripper{
		base:    base,
		creds:   creds,
		signer:  v4.NewSigner(),
		region:  c.Region,
		service: c.Service,
		roleArn: c.RoleArn,
		now:     time.Now,
	}, nil
}

// NewAWSCredentialsProvider resolves the credential source of c: the SDK
// default chain or static keys, optionally wrapped by AssumeRole. The result
// is cached and refreshed before expiry.
func NewAWSCredentialsProvider(ctx context.Context, c SigV4Config) (aws.CredentialsProvider, error) {
	var awsCfg aws.Config
	if c.CredentialType == AWSCredentialKeys {
		// Build static credentials without LoadDefaultConfig so host AWS_PROFILE
		// or ~/.aws/config settings cannot break or redirect explicit-key datasources.
		staticCreds := credentials.NewStaticCredentialsProvider(c.AccessKey, c.SecretKey, "")
		if c.RoleArn == "" {
			return staticCreds, nil
		}
		awsCfg = aws.Config{
			Region:      c.Region,
			Credentials: staticCreds,
		}
	} else {
		var err error
		awsCfg, err = config.LoadDefaultConfig(ctx, config.WithRegion(c.Region))
		if err != nil {
			return nil, fmt.Errorf("load aws config: %w", err)
		}
	}

	if c.RoleArn == "" {
		return awsCfg.Credentials, nil
	}

	stsClient := sts.NewFromConfig(awsCfg, func(o *sts.Options) {
		if c.StsEndpoint != "" {
			o.BaseEndpoint = aws.String(c.StsEndpoint)
		}
	})
	provider := stscreds.NewAssumeRoleProvider(stsClient, c.RoleArn, func(o *stscreds.AssumeRoleOptions) {
		o.RoleSessionName = roleSessionName
		if c.ExternalId != "" {
			o.ExternalID = aws.String(c.ExternalId)
		}
	})
	return aws.NewCredentialsCache(provider), nil
}

func (rt *sigV4RoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	payloadHash, body, err := hashBody(req)
	if err != nil {
		return nil, err
	}

	// RoundTrippers must not modify the caller's request.
	r := req.Clone(req.Context())
	// The payload is already buffered (or empty), so clear chunked transfer
	// encoding; otherwise Go's http.Transport omits Content-Length on the wire
	// while the SigV4 signer signs content-length whenever r.ContentLength > 0.
	r.TransferEncoding = nil
	if len(body) > 0 {
		r.Body = io.NopCloser(bytes.NewReader(body))
		r.ContentLength = int64(len(body))
		r.GetBody = func() (io.ReadCloser, error) {
			return io.NopCloser(bytes.NewReader(body)), nil
		}
	} else {
		// Go's http.Transport falls back to Transfer-Encoding: chunked for
		// POST/PUT/PATCH when ContentLength == 0 and Body is a non-nil reader
		// other than http.NoBody (e.g. an empty io.MultiReader from dsProxy).
		r.Body = http.NoBody
		r.ContentLength = 0
		r.GetBody = func() (io.ReadCloser, error) {
			return http.NoBody, nil
		}
	}

	// Drop any client/proxy-supplied AWS auth headers before signing so they
	// cannot be signed over or linger when static keys have no SessionToken.
	for k := range r.Header {
		switch strings.ToLower(k) {
		case "authorization", "x-amz-date", "x-amz-security-token":
			delete(r.Header, k)
		}
	}
	// The SDK sets this header in a middleware, not in the signer. aoss rejects
	// requests without it, and aps/es accept it.
	r.Header.Set("X-Amz-Content-Sha256", payloadHash)

	creds, err := rt.creds.Retrieve(r.Context())
	if err != nil {
		if rt.roleArn != "" {
			return nil, newError(CodeAssumeRoleFailed, fmt.Errorf("assume role %s: %w", rt.roleArn, err))
		}
		return nil, newError(CodeNoCredentials, err)
	}

	// Sign only stable required headers (Host, Content-Length, Content-Type and
	// X-Amz-*) on a header-filtered clone. Otherwise httputil.ReverseProxy's
	// X-Forwarded-For and ingress/browser headers enter SignedHeaders, and any
	// downstream proxy/ALB mutation triggers 403 SignatureDoesNotMatch.
	signReq := r.Clone(r.Context())
	signReq.Header = make(http.Header)
	for k, v := range r.Header {
		lk := strings.ToLower(k)
		if lk == "content-type" || strings.HasPrefix(lk, "x-amz-") {
			signReq.Header[k] = append([]string(nil), v...)
		}
	}
	if err := rt.signer.SignHTTP(r.Context(), creds, signReq, payloadHash, rt.service, rt.region, rt.now()); err != nil {
		return nil, fmt.Errorf("sigv4 sign: %w", err)
	}
	r.Host = signReq.Host
	// SignHTTP rewrites signReq.URL.RawQuery into RFC 3986 form ('+' -> '%20',
	// sorted values, bare flags -> 'k='); propagate it so the wire query matches
	// the canonical query string AWS verifies against.
	r.URL.RawQuery = signReq.URL.RawQuery
	r.Header.Set("Authorization", signReq.Header.Get("Authorization"))
	r.Header.Set("X-Amz-Date", signReq.Header.Get("X-Amz-Date"))
	if tok := signReq.Header.Get("X-Amz-Security-Token"); tok != "" {
		r.Header.Set("X-Amz-Security-Token", tok)
	}
	return rt.base.RoundTrip(r)
}

// hashBody reads the request body (if any) and returns its SHA-256 and bytes.
// A nil byte slice means the request had no body.
func hashBody(req *http.Request) (string, []byte, error) {
	if req.Body == nil || req.Body == http.NoBody {
		return emptyPayloadHash, nil, nil
	}
	defer req.Body.Close()

	body, err := io.ReadAll(io.LimitReader(req.Body, maxSignedBody+1))
	if err != nil {
		return "", nil, fmt.Errorf("read request body for sigv4: %w", err)
	}
	if len(body) > maxSignedBody {
		return "", nil, fmt.Errorf("request body exceeds %d bytes, too large to sign", maxSignedBody)
	}
	if len(body) == 0 {
		return emptyPayloadHash, nil, nil
	}
	sum := sha256.Sum256(body)
	return hex.EncodeToString(sum[:]), body, nil
}

func (rt *sigV4RoundTripper) CloseIdleConnections() {
	closeIdle(rt.base)
}
