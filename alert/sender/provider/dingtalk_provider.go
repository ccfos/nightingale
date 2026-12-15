package provider

import (
	"context"

	"github.com/ccfos/nightingale/v6/models"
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

	resp, err := SendHTTPRequest(httpConfig, req.Events, req.TplContent,
		req.CustomParams, req.Sendtos, req.HttpClient)
	return &NotifyResult{Target: getNotifyTarget(req.CustomParams, req.Sendtos), Response: resp, Err: err}
}
