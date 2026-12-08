package provider

import (
	"context"
	"encoding/json"
	"maps"
	"strings"

	"github.com/ccfos/nightingale/v6/models"
	"github.com/toolkits/pkg/logger"
)

type DingtalkProvider struct{}

func (p *DingtalkProvider) Ident() string {
	return models.Dingtalk
}

func (p *DingtalkProvider) Check(config *models.NotifyChannelConfig) error {
	return validateSimpleHTTPConfig(p.Ident(), []string{"access_token"}, config)
}

func (p *DingtalkProvider) Notify(ctx context.Context, req *NotifyRequest) *NotifyResult {
	// 内部使用 http_common.SendHTTPRequest 发送
	httpConfig := req.Config.RequestConfig.HTTPRequestConfig

	// 与 feishucard/larkcard 一致：事件里有截图、且确实填了 app_key/app_secret 时，才走钉钉应用接口
	// 上传图片并注入 shot_image_key。只判断结构体非 nil 是不够的：提交上来的 request_config 里可能
	// 带着一份字段全空的 dingtalk_request_config，那会把群机器人通知整条拐进应用模式并失败。
	// 上传链路的任何失败都只告警：可选的截图能力不该把通知本身掐掉。
	events := req.Events
	imageBase64 := ""
	imageEventIndex := -1
	for i, event := range events {
		if imageBase64 = pickImageBase64([]*models.AlertCurEvent{event}); imageBase64 != "" {
			imageEventIndex = i
			break
		}
	}
	var appKey, appSecret string
	if c := req.Config.RequestConfig.DingtalkRequestConfig; c != nil {
		appKey = strings.TrimSpace(c.AppKey)
		appSecret = strings.TrimSpace(c.AppSecret)
	}
	if imageBase64 != "" && appKey != "" && appSecret != "" {
		accessToken, err := GetAccessToken(ctx, req.HttpClient, appKey, appSecret)
		if err != nil {
			logger.Warningf("get dingtalk access token failed: %s", err.Error())
		}
		if accessToken != "" {
			imageMediaID, err := UploadMedia(ctx, req.HttpClient, accessToken, "image", imageBase64)
			if err != nil {
				logger.Warningf("upload dingtalk image failed: %s", err.Error())
			}
			if imageMediaID != "" {
				if req.CustomParams == nil {
					req.CustomParams = make(map[string]string, 1)
				}
				req.CustomParams["shot_image_key"] = imageMediaID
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
					config["snapshot_pic_url"] = imageMediaID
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
