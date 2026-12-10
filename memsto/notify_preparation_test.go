package memsto

import (
	"context"
	"testing"

	"github.com/ccfos/nightingale/v6/alert/sender/provider"
	"github.com/ccfos/nightingale/v6/models"
	nctx "github.com/ccfos/nightingale/v6/pkg/ctx"
)

type preparedNotifyTestProvider struct {
	prepared int
	sent     []string
	invalid  bool
}

func (p *preparedNotifyTestProvider) Ident() string                           { return "test" }
func (p *preparedNotifyTestProvider) Check(*models.NotifyChannelConfig) error { return nil }
func (p *preparedNotifyTestProvider) PrepareNotifyRequest(_ context.Context, req *provider.NotifyRequest) *provider.NotifyRequest {
	p.prepared++
	copied := *req
	copied.CustomParams = map[string]string{"prepared": "yes"}
	return &copied
}
func (p *preparedNotifyTestProvider) Notify(_ context.Context, req *provider.NotifyRequest) *provider.NotifyResult {
	if req.CustomParams["prepared"] != "yes" {
		p.invalid = true
	}
	p.sent = append(p.sent, req.Sendtos...)
	return &provider.NotifyResult{}
}
func TestNotifyPreparationBeforeRecipientFanout(t *testing.T) {
	for _, body := range []string{`{}`, `{"recipients":"{{$sendtos}}"}`} {
		t.Run(body, func(t *testing.T) {
			p := &preparedNotifyTestProvider{}
			req := &provider.NotifyRequest{Config: &models.NotifyChannelConfig{RequestType: "http", RequestConfig: &models.RequestConfig{HTTPRequestConfig: &models.HTTPRequestConfig{Request: models.RequestDetail{Body: body}}}}, Events: []*models.AlertCurEvent{{}}, Sendtos: []string{"first", "second"}}
			cache := &NotifyChannelCacheType{ctx: &nctx.Context{Ctx: context.Background()}}
			cache.processNotifyTask(&NotifyTask{Provider: p, Request: req})
			if p.prepared != 1 || p.invalid || len(p.sent) != 2 || p.sent[0] != "first" || p.sent[1] != "second" {
				t.Fatalf("unexpected preparation/fan-out: %+v", p)
			}
			if req.CustomParams != nil {
				t.Fatal("shared task request was changed")
			}
		})
	}
}
