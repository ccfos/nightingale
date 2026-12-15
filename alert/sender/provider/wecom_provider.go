package provider

import (
	"context"

	"github.com/ccfos/nightingale/v6/models"
)

type WecomProvider struct{}

func (p *WecomProvider) Ident() string {
	return models.Wecom
}

func (p *WecomProvider) Check(config *models.NotifyChannelConfig) error {
	return validateSimpleHTTPConfig(p.Ident(), []string{"key"}, config)
}

func (p *WecomProvider) Notify(ctx context.Context, req *NotifyRequest) *NotifyResult {
	httpConfig := req.Config.RequestConfig.HTTPRequestConfig
	resp, err := SendHTTPRequest(httpConfig, req.Events, req.TplContent,
		req.CustomParams, req.Sendtos, req.HttpClient)
	return &NotifyResult{Target: getNotifyTarget(req.CustomParams, req.Sendtos), Response: resp, Err: err}
}
