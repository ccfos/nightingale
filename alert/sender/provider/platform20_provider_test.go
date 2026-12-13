package provider

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/ccfos/nightingale/v6/models"
)

func platform20TestRequest(server *httptest.Server, token string, events ...*models.AlertCurEvent) *NotifyRequest {
	return &NotifyRequest{
		Config: &models.NotifyChannelConfig{
			Name: "2.0平台推送", Ident: models.RequestTypePlatform20, RequestType: models.RequestTypePlatform20, Enable: true,
			RequestConfig: &models.RequestConfig{Platform20RequestConfig: &models.Platform20RequestConfig{
				Endpoint: server.URL + "/api/site-control/alerts/ingest", Token: token,
			}},
		},
		Events: events, HttpClient: server.Client(),
	}
}

func TestPlatform20SendsEligibleAlertAndRecovery(t *testing.T) {
	token := base64.RawURLEncoding.EncodeToString([]byte(strings.Repeat("q", 32)))
	var events []map[string]interface{}
	var eventsLock sync.Mutex
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/site-control/alerts/ingest" ||
			r.Header.Get("Content-Type") != "application/json" || r.Header.Get("Authorization") != "Bearer "+token {
			t.Error("request did not follow the GVA ingest contract")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		var body map[string]interface{}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("invalid alert body: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		eventsLock.Lock()
		events = append(events, body)
		eventsLock.Unlock()
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()
	firing := &models.AlertCurEvent{
		Id: 10, IncidentID: "99574329-78c1-48b5-922b-a66821c7280d", Severity: 1, RuleName: "Link down",
		FirstTriggerTime: 1700000000, PromQl: "internal-only-expression",
		TagsJSON: []string{"device_name=Switch", "private_label=internal-only-tag"},
	}
	recovered := *firing
	recovered.Severity, recovered.IsRecovered, recovered.RecoverTime = 2, true, 1700000100
	req := platform20TestRequest(server, token, firing, &recovered, &models.AlertCurEvent{Severity: 3})
	if err := req.Config.Verify(); err != nil {
		t.Fatal(err)
	}
	p, ok := DefaultRegistry.Resolve(req.Config)
	if !ok {
		t.Fatal("2.0 platform provider is not registered")
	}
	result := p.Notify(context.Background(), req)
	eventsLock.Lock()
	defer eventsLock.Unlock()
	if result.Err != nil || len(events) != 2 || !strings.Contains(result.Response, "2 events; 1 skipped") {
		t.Fatalf("unexpected result %+v, received %d", result, len(events))
	}
	for _, event := range events {
		tags, ok := event["tags_map"].(map[string]interface{})
		if !ok || len(tags) != 1 || tags["device_name"] != "Switch" ||
			event["incident_id"] != firing.IncidentID || event["first_trigger_time"] != float64(firing.FirstTriggerTime) ||
			event["prom_ql"] != nil {
			t.Fatalf("unexpected API payload: %v", event)
		}
	}
	if events[0]["severity"] != float64(1) || events[0]["is_recovered"] != false ||
		events[1]["severity"] != float64(2) || events[1]["is_recovered"] != true ||
		events[1]["recover_time"] != float64(recovered.RecoverTime) {
		t.Fatal("wrong severity or recovery state")
	}
}

func TestPlatform20DoesNotFollowRedirectOrEchoReceiverBody(t *testing.T) {
	token := base64.RawURLEncoding.EncodeToString([]byte(strings.Repeat("q", 32)))
	var requests atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.Header().Set("Location", "/other")
		w.WriteHeader(http.StatusTemporaryRedirect)
		_, _ = w.Write([]byte(token))
	}))
	defer server.Close()
	req := platform20TestRequest(server, token, &models.AlertCurEvent{Id: 10, Severity: 2})
	result := (&Platform20Provider{}).Notify(context.Background(), req)
	if requests.Load() != 1 || result.Err == nil || !strings.Contains(result.Err.Error(), "307") ||
		strings.Contains(result.Err.Error(), token) || strings.Contains(result.Response, token) {
		t.Fatalf("redirect or receiver body was not handled safely: requests=%d", requests.Load())
	}
}
