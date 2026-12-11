package provider

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/toolkits/pkg/logger"
	"io"
	"net/http"
)

var dingtalkAppAccessTokenURL = "https://api.dingtalk.com/v1.0/oauth2/accessToken"

// GetAccessToken 获取钉钉应用 access_token。
func GetAccessToken(ctx context.Context, client *http.Client, appKey, appSecret string) (string, error) {
	if client == nil {
		return "", errors.New("http client not found")
	}
	if appKey == "" {
		return "", errors.New("app key cannot be empty")
	}
	if appSecret == "" {
		return "", errors.New("app secret cannot be empty")
	}

	reqBody, err := json.Marshal(map[string]string{
		"appKey":    appKey,
		"appSecret": appSecret,
	})
	if err != nil {
		return "", fmt.Errorf("marshal dingtalk gettoken request failed: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, dingtalkAppAccessTokenURL, bytes.NewReader(reqBody))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	respBytes, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", err
	}

	var result struct {
		AccessToken string `json:"accessToken"`
	}
	if err = json.Unmarshal(respBytes, &result); err != nil {
		return "", fmt.Errorf("parse dingtalk gettoken response failed: %w, body: %s", err, string(respBytes))
	}
	if result.AccessToken == "" {
		return "", fmt.Errorf("dingtalk gettoken failed or accessToken is empty, body: %s", string(respBytes))
	}
	logger.Infof("dingtalkapp get access token success")
	return result.AccessToken, nil
}
