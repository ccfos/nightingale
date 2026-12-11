package router

import (
	"context"
	"fmt"
	"maps"
	"reflect"
	"testing"

	"github.com/ccfos/nightingale/v6/alert/sender/provider"
	"github.com/ccfos/nightingale/v6/memsto"
	"github.com/ccfos/nightingale/v6/models"
	"github.com/ccfos/nightingale/v6/pkg/ctx"
)

// The fake extension models optional preparation, including a failed attachment.
// Call the real shared test-send entry point; do not prepare the request in the test.
type testSendProvider struct {
	requests []*provider.NotifyRequest
}

func (p *testSendProvider) Ident() string                           { return "test-preparation" }
func (p *testSendProvider) Check(*models.NotifyChannelConfig) error { return nil }
func (p *testSendProvider) Notify(_ context.Context, req *provider.NotifyRequest) *provider.NotifyResult {
	p.requests = append(p.requests, req)
	return &provider.NotifyResult{Response: "sent"}
}

type preparingTestSendProvider struct {
	*testSendProvider
	calls, attempts int
	fail            bool
	original        *provider.NotifyRequest
}

func (p *preparingTestSendProvider) PrepareNotifyRequest(_ context.Context, req *provider.NotifyRequest) *provider.NotifyRequest {
	p.calls++
	p.original = req
	if req.CustomParams["shot_image_key"] != "" || len(req.Events[0].ShotImageBase64) == 0 {
		return req
	}
	p.attempts++
	copied := *req
	copied.CustomParams = maps.Clone(req.CustomParams)
	event := *req.Events[0]
	event.ShotImageBase64 = nil
	copied.Events = []*models.AlertCurEvent{&event}
	if !p.fail {
		copied.CustomParams["shot_image_key"] = "prepared"
		event.RuleConfigJson = map[string]interface{}{"snapshot_pic_url": "prepared"}
	}
	return &copied
}

func TestSendToNotifyChannelPreparesBeforeFanout(t *testing.T) {
	for _, batch := range []bool{false, true} {
		for _, mode := range []string{"success", "failure", "no image", "existing key", "no preparer"} {
			t.Run(fmt.Sprintf("batch=%v/%s", batch, mode), func(t *testing.T) {
				sink := &testSendProvider{}
				preparing := &preparingTestSendProvider{testSendProvider: sink, fail: mode == "failure"}
				var p provider.NotifyChannelProvider = preparing
				if mode == "no preparer" {
					p = sink
				}
				oldRegistry := provider.DefaultRegistry
				provider.DefaultRegistry = provider.NewRegistry()
				provider.DefaultRegistry.Register(p)
				t.Cleanup(func() { provider.DefaultRegistry = oldRegistry })

				users := &memsto.UserCacheType{}
				users.Set(map[int64]*models.User{1: {Id: 1, Email: "first@example.test"}, 2: {Id: 2, Email: "second@example.test"}}, 2, 0, 0, 0)
				body := `{"to":"{{$sendto}}"}`
				if batch {
					body = `{"to":"{{$sendtos}}"}`
				}
				channel := &models.NotifyChannelConfig{Ident: p.Ident(), RequestType: "http",
					ParamConfig:   &models.NotifyParamConfig{UserInfo: &models.UserInfo{ContactKey: "email"}},
					RequestConfig: &models.RequestConfig{HTTPRequestConfig: &models.HTTPRequestConfig{URL: "https://unused.example.test", Method: "POST", Request: models.RequestDetail{Body: body}}},
				}
				event := &models.AlertCurEvent{Hash: "test-event", ShotImageBase64: map[string]string{"screenshot": "original"}}
				if mode == "no image" {
					event.ShotImageBase64 = nil
				}
				params := map[string]interface{}{"user_ids": []int64{1, 2}, "keep": "unchanged"}
				if mode == "existing key" {
					params["shot_image_key"] = "existing"
				}
				response, err := sendToNotifyChannel(ctx.NewContext(context.Background(), nil, true), users, nil, models.NotifyConfig{Params: params}, channel, []*models.AlertCurEvent{event}, nil, "")
				if err != nil || response != "sent" {
					t.Fatalf("response=%q err=%v", response, err)
				}
				wantCalls := 2
				if batch {
					wantCalls = 1
				}
				if len(sink.requests) != wantCalls {
					t.Fatalf("sends=%d want=%d", len(sink.requests), wantCalls)
				}
				var recipients []string
				for _, req := range sink.requests {
					recipients = append(recipients, req.Sendtos...)
					wantKey := ""
					if mode == "success" {
						wantKey = "prepared"
					}
					if mode == "existing key" {
						wantKey = "existing"
					}
					if req.CustomParams["shot_image_key"] != wantKey || req.CustomParams["keep"] != "unchanged" {
						t.Fatalf("unexpected parameters: %v", req.CustomParams)
					}
					if (mode == "success" || mode == "failure") && len(req.Events[0].ShotImageBase64) != 0 {
						t.Fatal("recipient received unprepared attachment")
					}
				}
				wantRecipients := []string{"first@example.test", "second@example.test"}
				if !reflect.DeepEqual(recipients, wantRecipients) {
					t.Fatalf("recipients=%v", recipients)
				}
				if mode != "no preparer" {
					wantAttempts := 0
					if mode == "success" || mode == "failure" {
						wantAttempts = 1
					}
					if preparing.calls != 1 || preparing.attempts != wantAttempts {
						t.Fatalf("preparations=%d attempts=%d", preparing.calls, preparing.attempts)
					}
					if !reflect.DeepEqual(preparing.original.Sendtos, wantRecipients) {
						t.Fatal("fan-out mutated original recipients")
					}
					if preparing.original.CustomParams["shot_image_key"] == "prepared" {
						t.Fatal("preparation mutated original parameters")
					}
				}
				if mode != "no image" && event.ShotImageBase64["screenshot"] != "original" {
					t.Fatal("shared screenshot changed")
				}
				if params["shot_image_key"] == "prepared" {
					t.Fatal("notify config changed")
				}
			})
		}
	}
}

// Exercise the saved-channel entry used by test-fire, including database template
// loading and actual rendering. Calling preparation directly would miss ordering bugs.
func TestSendNotifyChannelMessageRendersPreparedSnapshot(t *testing.T) {
	for _, fail := range []bool{false, true} {
		t.Run(fmt.Sprintf("failure=%v", fail), func(t *testing.T) {
			_, c, _ := setupTestFire(t)
			c.Ctx = context.Background()
			if err := c.DB.AutoMigrate(&models.NotifyChannelConfig{}, &models.MessageTemplate{}); err != nil {
				t.Fatal(err)
			}
			sink := &testSendProvider{}
			p := &preparingTestSendProvider{testSendProvider: sink, fail: fail}
			oldRegistry := provider.DefaultRegistry
			provider.DefaultRegistry = provider.NewRegistry()
			provider.DefaultRegistry.Register(p)
			t.Cleanup(func() { provider.DefaultRegistry = oldRegistry })
			channel := &models.NotifyChannelConfig{Ident: p.Ident(), Name: "snapshot-test", Enable: true, RequestType: "http",
				ParamConfig:   &models.NotifyParamConfig{UserInfo: &models.UserInfo{ContactKey: "email"}},
				RequestConfig: &models.RequestConfig{HTTPRequestConfig: &models.HTTPRequestConfig{URL: "https://unused.example.test", Method: "POST"}},
			}
			if err := c.DB.Create(channel).Error; err != nil {
				t.Fatal(err)
			}
			tpl := &models.MessageTemplate{Name: "snapshot-test", NotifyChannelIdent: channel.Ident,
				Content: map[string]string{"content": `{{if $event.RuleConfigJson.snapshot_pic_url}}image={{$event.RuleConfigJson.snapshot_pic_url}}{{else}}no image{{end}}`},
			}
			if err := c.DB.Create(tpl).Error; err != nil {
				t.Fatal(err)
			}
			users := &memsto.UserCacheType{}
			users.Set(map[int64]*models.User{1: {Id: 1, Email: "first@example.test"}, 2: {Id: 2, Email: "second@example.test"}}, 2, 0, 0, 0)
			event := &models.AlertCurEvent{Hash: "test-fire-snapshot", RuleConfigJson: map[string]interface{}{"keep": "original"}, ShotImageBase64: map[string]string{"screenshot": "original"}}
			config := models.NotifyConfig{ChannelID: channel.ID, TemplateID: tpl.ID, Params: map[string]interface{}{"user_ids": []int64{1, 2}}}
			if _, err := SendNotifyChannelMessage(c, users, nil, config, []*models.AlertCurEvent{event}); err != nil {
				t.Fatal(err)
			}
			if p.calls != 1 || p.attempts != 1 || len(sink.requests) != 2 {
				t.Fatalf("prepare=%d attempts=%d sends=%d", p.calls, p.attempts, len(sink.requests))
			}
			wantContent, wantKey := "image=prepared", "prepared"
			if fail {
				wantContent, wantKey = "no image", ""
			}
			for _, req := range sink.requests {
				if fmt.Sprint(req.TplContent["content"]) != wantContent || req.CustomParams["shot_image_key"] != wantKey {
					t.Fatalf("template=%v params=%v", req.TplContent, req.CustomParams)
				}
			}
			if event.RuleConfigJson.(map[string]interface{})["snapshot_pic_url"] != nil || event.ShotImageBase64["screenshot"] != "original" {
				t.Fatal("shared event was changed")
			}
		})
	}
}
