package provider

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestNotificationAuthHelpers(t *testing.T) {
	for _, tc := range []struct {
		name, host, key, response string
		get                       func(context.Context, *http.Client, string, string) (string, error)
	}{
		{"dingtalk", "api.dingtalk.com", "appKey", `{"accessToken":"token"}`, GetAccessToken},
		{"feishu", "open.feishu.cn", "app_id", `{"code":0,"tenant_access_token":"token"}`, getFeishuTenantAccessToken},
		{"lark", "open.larksuite.com", "app_id", `{"code":0,"tenant_access_token":"token"}`, GetLarkTenantAccessToken},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := tc.get(context.Background(), nil, "app", "secret"); err == nil {
				t.Fatal("expected missing client error")
			}
			for _, success := range []bool{true, false} {
				client := &http.Client{Transport: notificationTransport(func(r *http.Request) (*http.Response, error) {
					if r.URL.Host != tc.host || r.Method != http.MethodPost {
						t.Fatalf("unexpected request: %s %s", r.Method, r.URL)
					}
					var body map[string]string
					if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
						t.Fatal(err)
					}
					if body[tc.key] != "app" {
						t.Fatalf("unexpected credentials: %v", body)
					}
					response := tc.response
					if !success {
						response = `{}`
					}
					return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(response)), Header: make(http.Header)}, nil
				})}
				token, err := tc.get(context.Background(), client, "app", "secret")
				if success && (err != nil || token != "token") {
					t.Fatalf("token=%q error=%v", token, err)
				}
				if !success && err == nil {
					t.Fatal("expected missing token error")
				}
			}
		})
	}
}
