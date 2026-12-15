package provider

import (
	"context"

	"github.com/ccfos/nightingale/v6/models"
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

	resp, err := SendHTTPRequest(httpConfig, req.Events, req.TplContent,
		req.CustomParams, req.Sendtos, req.HttpClient)
	return &NotifyResult{Target: getNotifyTarget(req.CustomParams, req.Sendtos), Response: resp, Err: err}
}
