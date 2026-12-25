package provider

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ccfos/nightingale/v6/models"
)

const (
	testFarazSMSAPIKey     = "faraz-secret-api-key"
	testFarazSMSLineNumber = "90008361"
	testFarazSMSPattern    = "alertcode1"
	testFarazSMSPhoneA     = "09121234567"
	testFarazSMSPhoneB     = "09129876543"
)

func farazSMSReq(baseURL, mode string, mutate func(*models.FarazSMSRequestConfig), sendtos ...string) *NotifyRequest {
	cfg := &models.FarazSMSRequestConfig{
		ApiKey:              testFarazSMSAPIKey,
		LineNumber:          testFarazSMSLineNumber,
		Mode:                mode,
		BaseURL:             baseURL,
		NativeNetworkConfig: fastRetry(),
	}
	if mode == farazSMSModePattern {
		cfg.PatternCode = testFarazSMSPattern
	}
	if mutate != nil {
		mutate(cfg)
	}
	if len(sendtos) == 0 {
		sendtos = []string{testFarazSMSPhoneA, testFarazSMSPhoneB, testFarazSMSPhoneA}
	}
	req := webhookReq(models.RequestTypeFarazSMS, &models.RequestConfig{FarazSMSRequestConfig: cfg}, map[string]string{
		"rule":  "cpu",
		"value": "92",
	})
	req.Config.ParamConfig = &models.NotifyParamConfig{UserInfo: &models.UserInfo{ContactKey: "phone"}}
	req.Sendtos = sendtos
	req.TplContent["content"] = "CPU > 90% on db-01"
	return req
}

func farazSMSOK() string {
	return `{"status":"success","message":"","data":{"id":6976329,"type":"simple","status":"in-queue"}}`
}

func TestFarazSMSIdentAndDefaultRegistry(t *testing.T) {
	p := &FarazSMSProvider{}
	if p.Ident() != models.FarazSMS {
		t.Fatalf("Ident() = %q, want %q", p.Ident(), models.FarazSMS)
	}
	nc := farazSMSReq("https://api.farazsms.com", farazSMSModeSimple, nil).Config
	if err := nc.Verify(); err != nil {
		t.Fatal(err)
	}
	got, ok := DefaultRegistry.Resolve(nc)
	if !ok || got.Ident() != models.FarazSMS {
		t.Fatalf("farazsms should resolve to its provider, got %v", got)
	}
	if _, found := DefaultRegistry.Get(models.FarazSMS); !found {
		t.Fatal("FarazSMSProvider is not registered in DefaultRegistry")
	}
	legacy := &models.NotifyChannelConfig{Ident: models.FarazSMS, RequestType: "http",
		RequestConfig: &models.RequestConfig{HTTPRequestConfig: &models.HTTPRequestConfig{URL: "https://example.com", Method: "POST"}}}
	if got, ok := DefaultRegistry.Resolve(legacy); !ok || got.Ident() != "callback" {
		t.Fatalf("legacy http farazsms record should fall back to callback, got %v", got)
	}
	if _, err := models.GetHTTPClient(nc); err != nil {
		t.Fatalf("GetHTTPClient: %v", err)
	}
}

func TestFarazSMSCheckValidation(t *testing.T) {
	p := &FarazSMSProvider{}
	valid := farazSMSReq("https://api.farazsms.com", "", nil).Config
	if err := p.Check(valid); err != nil {
		t.Fatalf("valid simple config rejected: %v", err)
	}
	pattern := farazSMSReq("https://api.farazsms.com", farazSMSModePattern, nil).Config
	if err := p.Check(pattern); err != nil {
		t.Fatalf("valid pattern config rejected: %v", err)
	}

	cases := []struct {
		name   string
		mutate func(*models.FarazSMSRequestConfig)
	}{
		{name: "missing api key", mutate: func(c *models.FarazSMSRequestConfig) { c.ApiKey = "" }},
		{name: "missing line number", mutate: func(c *models.FarazSMSRequestConfig) { c.LineNumber = "" }},
		{name: "invalid mode", mutate: func(c *models.FarazSMSRequestConfig) { c.Mode = "voice" }},
		{name: "negative retry times", mutate: func(c *models.FarazSMSRequestConfig) { c.RetryTimes = -1 }},
		{name: "negative retry sleep", mutate: func(c *models.FarazSMSRequestConfig) { c.RetrySleep = -1 }},
		{name: "pattern without code", mutate: func(c *models.FarazSMSRequestConfig) { c.Mode = farazSMSModePattern; c.PatternCode = "" }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := farazSMSReq("https://api.farazsms.com", farazSMSModeSimple, tc.mutate)
			if err := p.Check(req.Config); err == nil {
				t.Fatal("invalid config accepted")
			}
		})
	}

	req := farazSMSReq("https://api.farazsms.com", farazSMSModeSimple, func(c *models.FarazSMSRequestConfig) {
		c.ApiKey = "{{.faraz_api_key}}"
		c.LineNumber = "{{.faraz_line}}"
	})
	if err := p.Check(req.Config); err != nil {
		t.Fatalf("variable references rejected before send: %v", err)
	}
	req = farazSMSReq("https://api.farazsms.com", farazSMSModePattern, func(c *models.FarazSMSRequestConfig) {
		c.PatternCode = "{{.faraz_pattern}}"
	})
	if err := p.Check(req.Config); err != nil {
		t.Fatalf("pattern variable reference rejected before send: %v", err)
	}
	req = farazSMSReq("https://api.farazsms.com", "{{.faraz_mode}}", nil)
	if err := p.Check(req.Config); err != nil {
		t.Fatalf("mode variable reference rejected before send: %v", err)
	}
}

func TestFarazSMSNotifySimpleSuccess(t *testing.T) {
	srv, got := newCaptureServer(t, always(http.StatusOK, farazSMSOK()))
	req := farazSMSReq(srv.URL, farazSMSModeSimple, nil)
	res := (&FarazSMSProvider{}).Notify(context.Background(), req)
	if res.Err != nil {
		t.Fatalf("simple notify failed: %+v", res)
	}
	noLeak(t, res, testFarazSMSAPIKey)
	if res.Target != testFarazSMSPhoneA+","+testFarazSMSPhoneB {
		t.Fatalf("target = %q", res.Target)
	}
	calls := got()
	if len(calls) != 1 {
		t.Fatalf("simple mode should send one request, got %d", len(calls))
	}
	r := calls[0]
	if r.Method != http.MethodPost || r.Path != farazSMSSimplePath {
		t.Fatalf("unexpected request: %s %s", r.Method, r.Path)
	}
	if r.Header.Get("Api-Key") != testFarazSMSAPIKey {
		t.Fatalf("Api-Key header = %q", r.Header.Get("Api-Key"))
	}
	if r.Header.Get("Content-Type") != "application/json" || r.Header.Get("Accept") != "application/json" {
		t.Fatalf("missing JSON headers: %v", r.Header)
	}
	body := r.json(t)
	if body["text"] != req.TplContent["content"] || body["line_number"] != testFarazSMSLineNumber || body["number_format"] != "english" {
		t.Fatalf("unexpected simple body: %v", body)
	}
	recipients, _ := body["recipients"].([]interface{})
	if len(recipients) != 2 || recipients[0] != testFarazSMSPhoneA || recipients[1] != testFarazSMSPhoneB {
		t.Fatalf("recipients = %v", body["recipients"])
	}
}

func TestFarazSMSNotifyPatternSuccess(t *testing.T) {
	srv, got := newCaptureServer(t, always(http.StatusOK, `{"status":"success","message":"","data":{"id":6976329,"type":"pattern","status":"in-queue"}}`))
	req := farazSMSReq(srv.URL, farazSMSModePattern, nil)
	res := (&FarazSMSProvider{}).Notify(context.Background(), req)
	if res.Err != nil {
		t.Fatalf("pattern notify failed: %+v", res)
	}
	noLeak(t, res, testFarazSMSAPIKey)
	calls := got()
	if len(calls) != 2 {
		t.Fatalf("pattern mode should send once per recipient, got %d", len(calls))
	}
	seen := map[string]bool{}
	for _, r := range calls {
		if r.Method != http.MethodPost || r.Path != farazSMSPatternPath {
			t.Fatalf("unexpected request: %s %s", r.Method, r.Path)
		}
		if r.Header.Get("Api-Key") != testFarazSMSAPIKey {
			t.Fatalf("Api-Key header = %q", r.Header.Get("Api-Key"))
		}
		body := r.json(t)
		if body["code"] != testFarazSMSPattern || body["line_number"] != testFarazSMSLineNumber || body["number_format"] != "english" {
			t.Fatalf("unexpected pattern body: %v", body)
		}
		recipient, _ := body["recipient"].(string)
		if recipient != testFarazSMSPhoneA && recipient != testFarazSMSPhoneB {
			t.Fatalf("unexpected recipient %q", recipient)
		}
		seen[recipient] = true
		attrs, _ := body["attributes"].(map[string]interface{})
		if attrs["content"] != req.TplContent["content"] || attrs["rule"] != "cpu" || attrs["value"] != "92" {
			t.Fatalf("attributes = %v", body["attributes"])
		}
	}
	if !seen[testFarazSMSPhoneA] || !seen[testFarazSMSPhoneB] {
		t.Fatalf("missing pattern recipients: %v", seen)
	}
}

func TestFarazSMSNotifyErrorsAndRetry(t *testing.T) {
	p := &FarazSMSProvider{}
	req := farazSMSReq("http://127.0.0.1:1", farazSMSModeSimple, nil)
	req.Sendtos = nil
	if res := p.Notify(context.Background(), req); res.Err == nil {
		t.Fatal("empty recipients accepted")
	}
	req.Sendtos = []string{" ", ""}
	if res := p.Notify(context.Background(), req); res.Err == nil {
		t.Fatal("blank recipients accepted")
	}

	srv4xx := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		w.Write([]byte(`{"status":"error","data":null,"message":"Unauthorized"}`))
	}))
	t.Cleanup(srv4xx.Close)
	req = farazSMSReq(srv4xx.URL, farazSMSModeSimple, func(c *models.FarazSMSRequestConfig) { c.RetryTimes = 2 })
	req.Sendtos = []string{testFarazSMSPhoneA}
	res := p.Notify(context.Background(), req)
	if res.Err == nil || !strings.Contains(res.Err.Error(), "Unauthorized") {
		t.Fatalf("4xx should fail: %+v", res)
	}
	noLeak(t, res, testFarazSMSAPIKey)

	calls := 0
	srv5xx := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.Header().Set("Retry-After", "0")
		w.WriteHeader(http.StatusBadGateway)
		w.Write([]byte(`{"status":"error","message":"upstream"}`))
	}))
	t.Cleanup(srv5xx.Close)
	req = farazSMSReq(srv5xx.URL, farazSMSModeSimple, func(c *models.FarazSMSRequestConfig) {
		c.RetryTimes = 2
		c.RetrySleep = 1
	})
	req.Sendtos = []string{testFarazSMSPhoneA}
	res = p.Notify(context.Background(), req)
	if res.Err == nil || calls != 3 {
		t.Fatalf("5xx should retry RetryTimes extra attempts: err=%v calls=%d", res.Err, calls)
	}

	calls = 0
	srvRetry := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if calls == 1 {
			w.Header().Set("Retry-After", "0")
			w.WriteHeader(http.StatusInternalServerError)
			w.Write([]byte(`{"status":"error","message":"try again"}`))
			return
		}
		w.WriteHeader(http.StatusOK)
		w.Write([]byte(farazSMSOK()))
	}))
	t.Cleanup(srvRetry.Close)
	req = farazSMSReq(srvRetry.URL, farazSMSModeSimple, func(c *models.FarazSMSRequestConfig) {
		c.RetryTimes = 2
		c.RetrySleep = 1
	})
	req.Sendtos = []string{testFarazSMSPhoneA}
	res = p.Notify(context.Background(), req)
	if res.Err != nil || calls != 2 {
		t.Fatalf("retry after 5xx failed: %+v calls=%d", res, calls)
	}
}

func TestFarazSMSNotifyExpandsUserVars(t *testing.T) {
	withUserVariables(t, map[string]string{
		"faraz_api_key": testFarazSMSAPIKey,
		"faraz_line":    testFarazSMSLineNumber,
	})
	srv, got := newCaptureServer(t, always(http.StatusOK, farazSMSOK()))
	req := farazSMSReq(srv.URL, farazSMSModeSimple, func(c *models.FarazSMSRequestConfig) {
		c.ApiKey = "{{.faraz_api_key}}"
		c.LineNumber = "{{.faraz_line}}"
	})
	req.Sendtos = []string{testFarazSMSPhoneA}
	res := (&FarazSMSProvider{}).Notify(context.Background(), req)
	if res.Err != nil {
		t.Fatalf("expanded notify failed: %+v", res)
	}
	r := got()[0]
	if r.Header.Get("Api-Key") != testFarazSMSAPIKey {
		t.Fatalf("expanded Api-Key = %q", r.Header.Get("Api-Key"))
	}
	body := r.json(t)
	if body["line_number"] != testFarazSMSLineNumber {
		t.Fatalf("expanded line_number = %v", body["line_number"])
	}
}

func TestFarazSMSDefaultBaseURLWhenEmpty(t *testing.T) {
	cfg := models.FarazSMSRequestConfig{}
	if got := farazSMSBaseURL(&cfg); got != farazSMSDefaultBaseURL {
		t.Fatalf("default base URL = %q", got)
	}
}

func TestFarazSMSNotifyRejectsAPIErrorStatus(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		w.Write([]byte(`{"status":"error","message":"invalid line","data":null}`))
	}))
	t.Cleanup(srv.Close)
	req := farazSMSReq(srv.URL, farazSMSModeSimple, func(c *models.FarazSMSRequestConfig) { c.RetryTimes = 0 })
	req.Sendtos = []string{testFarazSMSPhoneA}
	res := (&FarazSMSProvider{}).Notify(context.Background(), req)
	if res.Err == nil || !strings.Contains(res.Err.Error(), "invalid line") {
		t.Fatalf("API error status accepted: %+v", res)
	}
}

func TestFarazSMSCheckNilAndWrongType(t *testing.T) {
	p := &FarazSMSProvider{}
	if err := p.Check(nil); err == nil {
		t.Fatal("nil config accepted")
	}
	if err := p.Check(&models.NotifyChannelConfig{RequestType: "http"}); err == nil {
		t.Fatal("wrong request type accepted")
	}
	if err := p.Check(&models.NotifyChannelConfig{RequestType: models.RequestTypeFarazSMS}); err == nil {
		t.Fatal("nil request config accepted")
	}
}
