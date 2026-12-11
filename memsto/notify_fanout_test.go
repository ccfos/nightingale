package memsto

import (
	"context"
	"testing"

	"github.com/ccfos/nightingale/v6/alert/sender/provider"
	"github.com/ccfos/nightingale/v6/models"
	nctx "github.com/ccfos/nightingale/v6/pkg/ctx"
)

type recipientFanoutTestProvider struct {
	calls   int
	sent    []string
	invalid bool
}

func (p *recipientFanoutTestProvider) Ident() string                           { return "test" }
func (p *recipientFanoutTestProvider) Check(*models.NotifyChannelConfig) error { return nil }
func (p *recipientFanoutTestProvider) Notify(_ context.Context, req *provider.NotifyRequest) *provider.NotifyResult {
	if req.CustomParams["prepared"] != "yes" {
		p.invalid = true
	}
	p.calls++
	p.sent = append(p.sent, req.Sendtos...)
	return &provider.NotifyResult{}
}
func TestNotifyRecipientFanoutPreservesRequest(t *testing.T) {
	for _, body := range []string{`{}`, `{"recipients":"{{$sendtos}}"}`} {
		t.Run(body, func(t *testing.T) {
			p := &recipientFanoutTestProvider{}
			req := &provider.NotifyRequest{Config: &models.NotifyChannelConfig{RequestType: "http", RequestConfig: &models.RequestConfig{HTTPRequestConfig: &models.HTTPRequestConfig{Request: models.RequestDetail{Body: body}}}}, Events: []*models.AlertCurEvent{{}}, Sendtos: []string{"first", "second"}, CustomParams: map[string]string{"prepared": "yes"}}
			cache := &NotifyChannelCacheType{ctx: &nctx.Context{Ctx: context.Background()}}
			cache.processNotifyTask(&NotifyTask{Provider: p, Request: req})
			wantCalls := 2
			if cache.needBatchContacts(req.Config.RequestConfig.HTTPRequestConfig) {
				wantCalls = 1
			}
			if p.calls != wantCalls || p.invalid || len(p.sent) != 2 || p.sent[0] != "first" || p.sent[1] != "second" {
				t.Fatalf("unexpected recipient fan-out: %+v", p)
			}
			if req.CustomParams["prepared"] != "yes" || len(req.Sendtos) != 2 || req.Sendtos[0] != "first" || req.Sendtos[1] != "second" {
				t.Fatal("shared task request was changed")
			}
		})
	}
}
