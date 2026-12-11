package provider

import (
	"context"

	"github.com/ccfos/nightingale/v6/models"
)

type LarkCardProvider struct{}

func (p *LarkCardProvider) Ident() string {
	return models.LarkCard
}

func (p *LarkCardProvider) Check(config *models.NotifyChannelConfig) error {
	return validateSimpleHTTPConfig(p.Ident(), nil, config)
}

func (p *LarkCardProvider) Notify(ctx context.Context, req *NotifyRequest) *NotifyResult {
	resp, err := SendHTTPRequest(req.Config.RequestConfig.HTTPRequestConfig, req.Events, req.TplContent, req.CustomParams, req.Sendtos, req.HttpClient)
	return &NotifyResult{Target: getNotifyTarget(req.CustomParams, req.Sendtos), Response: resp, Err: err}
}
