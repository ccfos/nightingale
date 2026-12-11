package provider

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/ccfos/nightingale/v6/models"
)

type notificationTransport func(*http.Request) (*http.Response, error)

func (f notificationTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// 基础通知保留参数、文本和鉴权；截图由扩展上传，基础 Provider 只消费准备好的图片 key。
func TestBaseProvidersSendNotifications(t *testing.T) {
	for _, p := range []NotifyChannelProvider{&DingtalkProvider{}, &FeishuCardProvider{}, &LarkCardProvider{}, &WecomProvider{}, &FlashDutyProvider{}, &FeishuAppProvider{}} {
		for _, tc := range []struct {
			name        string
			inlineImage bool
			imageKey    string
		}{
			{name: "text only"},
			{name: "inline image without key", inlineImage: true},
			{name: "prepared image", inlineImage: true, imageKey: "prepared-image"},
		} {
			t.Run(p.Ident()+"/"+tc.name, func(t *testing.T) {
				calls := 0
				req := &NotifyRequest{
					Config: &models.NotifyChannelConfig{RequestConfig: &models.RequestConfig{
						HTTPRequestConfig:      &models.HTTPRequestConfig{URL: "https://notify.test/message", Method: "POST", RetryTimes: 1, Request: models.RequestDetail{Body: `{"key":"{{$params.custom_key}}","image":"{{$params.shot_image_key}}"}`}},
						DingtalkRequestConfig:  &models.DingtalkRequestConfig{AppKey: "app", AppSecret: "secret"},
						FeishuRequestConfig:    &models.FeishuRequestConfig{AppID: "app", AppSecret: "secret"},
						FeishuAppRequestConfig: &models.FeishuAppRequestConfig{AppID: "app", AppSecret: "secret", ReceiveIDType: "email"},
						FlashDutyRequestConfig: &models.FlashDutyRequestConfig{IntegrationUrl: "https://notify.test/message"},
					}},
					Events:       []*models.AlertCurEvent{{Hash: "event-hash"}},
					TplContent:   map[string]interface{}{"content": "notification body"},
					CustomParams: map[string]string{"custom_key": "prepared-key"}, Sendtos: []string{"a@example.com"},
				}
				req.CustomParams["shot_image_key"] = tc.imageKey
				if tc.inlineImage {
					req.Events[0].ShotImageBase64 = map[string]string{"image": "aW1hZ2U="}
				}
				req.HttpClient = &http.Client{Transport: notificationTransport(func(r *http.Request) (*http.Response, error) {
					calls++
					response := `{}`
					switch {
					case strings.Contains(r.URL.Path, "tenant_access_token"):
						if p.Ident() != "feishuapp" {
							t.Fatal("webhooks must not fetch tokens")
						}
						response = `{"code":0,"tenant_access_token":"token"}`
					case r.URL.Path == "/open-apis/im/v1/messages":
						var body map[string]string
						if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
							t.Fatal(err)
						}
						if !strings.Contains(body["content"], "notification body") {
							t.Fatalf("text missing from card: %s", body["content"])
						}
						var card struct {
							Body struct {
								Elements []struct {
									Tag      string `json:"tag"`
									ImageKey string `json:"img_key"`
								} `json:"elements"`
							} `json:"body"`
						}
						if err := json.Unmarshal([]byte(body["content"]), &card); err != nil {
							t.Fatal(err)
						}
						images := 0
						for _, element := range card.Body.Elements {
							if element.Tag == "img" {
								images++
								if element.ImageKey != tc.imageKey {
									t.Fatalf("unexpected card image key: %q", element.ImageKey)
								}
							}
						}
						wantImages := 0
						if tc.imageKey != "" {
							wantImages = 1
						}
						if images != wantImages {
							t.Fatalf("card images=%d, want %d", images, wantImages)
						}
						response = `{"code":0}`
					case r.URL.Host == "notify.test":
						if p.Ident() == FlashDutyIdent {
							var events []*models.AlertCurEvent
							if err := json.NewDecoder(r.Body).Decode(&events); err != nil {
								t.Fatal(err)
							}
							if len(events) != 1 || events[0].Hash != "event-hash" {
								t.Fatalf("event data lost: %+v", events)
							}
						} else {
							var body map[string]string
							if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
								t.Fatal(err)
							}
							if body["key"] != "prepared-key" || body["image"] != tc.imageKey {
								t.Fatalf("custom parameter lost: %v", body)
							}
						}
					default:
						t.Fatalf("base provider made an unexpected request (possibly an image upload): %s", r.URL)
					}
					return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(response))}, nil
				})}
				result := p.Notify(context.Background(), req)
				// 只允许通知请求及飞书应用鉴权；额外上传或补发图片都会失败。
				want := 1
				if p.Ident() == "feishuapp" {
					want = 2
				}
				if result.Err != nil || calls != want {
					t.Fatalf("result=%+v calls=%d", result, calls)
				}
			})
		}
	}
}
