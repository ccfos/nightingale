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

type imageBoundaryTransport func(*http.Request) (*http.Response, error)

func (f imageBoundaryTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// Base providers accept already prepared image keys but never upload inline images.
func TestBaseProvidersDoNotUploadImages(t *testing.T) {
	for _, p := range []NotifyChannelProvider{&DingtalkProvider{}, &FeishuCardProvider{}, &LarkCardProvider{}, &WecomProvider{}, &FlashDutyProvider{}, &FeishuAppProvider{}} {
		t.Run(p.Ident(), func(t *testing.T) {
			calls := 0
			req := &NotifyRequest{
				Config: &models.NotifyChannelConfig{RequestConfig: &models.RequestConfig{
					HTTPRequestConfig:      &models.HTTPRequestConfig{URL: "https://notify.test/message", Method: "POST", RetryTimes: 1, Request: models.RequestDetail{Body: `{"key":"{{$params.shot_image_key}}"}`}},
					DingtalkRequestConfig:  &models.DingtalkRequestConfig{AppKey: "app", AppSecret: "secret"},
					FeishuRequestConfig:    &models.FeishuRequestConfig{AppID: "app", AppSecret: "secret"},
					FeishuAppRequestConfig: &models.FeishuAppRequestConfig{AppID: "app", AppSecret: "secret", ReceiveIDType: "email"},
					FlashDutyRequestConfig: &models.FlashDutyRequestConfig{IntegrationUrl: "https://notify.test/message"},
				}},
				Events:       []*models.AlertCurEvent{{ShotImageBase64: map[string]string{"image": "aW1hZ2U="}}},
				CustomParams: map[string]string{"shot_image_key": "prepared-key"}, Sendtos: []string{"a@example.com"},
			}
			req.HttpClient = &http.Client{Transport: imageBoundaryTransport(func(r *http.Request) (*http.Response, error) {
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
					if !strings.Contains(body["content"], "prepared-key") {
						t.Fatalf("prepared key missing from card: %s", body["content"])
					}
					response = `{"code":0}`
				case r.URL.Host == "notify.test":
				default:
					t.Fatalf("base provider attempted image upload: %s", r.URL)
				}
				return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(response))}, nil
			})}
			result := p.Notify(context.Background(), req)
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
