package provider

import (
	"context"
	"encoding/json"
	"maps"
	"net/http"
	"strings"

	"github.com/ccfos/nightingale/v6/models"
	"github.com/toolkits/pkg/logger"
)

type FeishuCardProvider struct{}

func (p *FeishuCardProvider) Ident() string {
	return models.FeishuCard
}

func (p *FeishuCardProvider) Check(config *models.NotifyChannelConfig) error {
	return validateSimpleHTTPConfig(p.Ident(), nil, config)
}

func (p *FeishuCardProvider) Notify(ctx context.Context, req *NotifyRequest) *NotifyResult {
	httpConfig := req.Config.RequestConfig.HTTPRequestConfig

	// 当事件包含截图、且显式提供 app_id/app_secret 时，先上传图片并注入 shot_image_key，供卡片模板引用。
	events := req.Events
	imageBase64 := ""
	imageEventIndex := -1
	for i, event := range events {
		if imageBase64 = pickImageBase64([]*models.AlertCurEvent{event}); imageBase64 != "" {
			imageEventIndex = i
			break
		}
	}
	appConfig := req.Config.RequestConfig.FeishuRequestConfig

	var appID, appSecret string
	if appConfig != nil {
		appID = strings.TrimSpace(appConfig.AppID)
		appSecret = strings.TrimSpace(appConfig.AppSecret)
	}
	if imageBase64 != "" && appID != "" && appSecret != "" {
		token, err := getFeishuTenantAccessToken(ctx, req.HttpClient, appID, appSecret)
		if err != nil {
			logger.Warningf("get feishu tenant access token failed: %s", err.Error())
		} else {
			imageKey, err := uploadFeishuImage(ctx, req.HttpClient, token, imageBase64)
			if err != nil {
				logger.Warningf("upload feishu image failed: %s", err.Error())
			} else {
				if req.CustomParams == nil {
					req.CustomParams = make(map[string]string, 1)
				}
				req.CustomParams["shot_image_key"] = imageKey
				// 兼容存量模板，不影响其他通知渠道。
				event := *events[imageEventIndex]
				config := make(map[string]any)
				var configErr error
				if existing, ok := event.RuleConfigJson.(map[string]any); ok {
					// 只复制顶层，保留数值类型且不修改原事件。
					maps.Copy(config, existing)
				} else {
					configJSON := []byte(event.RuleConfig)
					if event.RuleConfigJson != nil {
						configJSON, configErr = json.Marshal(event.RuleConfigJson)
					}
					if configErr == nil && len(configJSON) > 0 {
						decoder := json.NewDecoder(strings.NewReader(string(configJSON)))
						decoder.UseNumber()
						configErr = decoder.Decode(&config)
					}
				}
				if configErr != nil {
					logger.Warningf("attach event snapshot: invalid rule config: %v", configErr)
				} else {
					if config == nil {
						config = make(map[string]any)
					}
					config["snapshot_pic_url"] = imageKey
					event.RuleConfigJson = config
					events = append([]*models.AlertCurEvent(nil), events...)
					events[imageEventIndex] = &event
				}
			}
		}
	}

	resp, err := SendHTTPRequest(httpConfig, events, req.TplContent,
		req.CustomParams, req.Sendtos, req.HttpClient)
	return &NotifyResult{Target: getNotifyTarget(req.CustomParams, req.Sendtos), Response: resp, Err: err}
}

func getFeishuTenantAccessToken(ctx context.Context, client *http.Client, appID, appSecret string) (string, error) {
	return getOpenPlatformTenantAccessToken(ctx, client, appID, appSecret, feishuAppTokenURL)
}

func uploadFeishuImage(ctx context.Context, client *http.Client, token, imageBase64 string) (string, error) {
	return uploadOpenPlatformImage(ctx, client, token, imageBase64, feishuImageURL)
}
