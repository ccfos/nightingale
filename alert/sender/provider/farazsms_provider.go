package provider

// FarazSMSProvider sends alert SMS through the Faraz SMS REST API.
// https://docs.farazsms.com
// https://farazsms.com
//
// Simple mode posts one JSON body to /ws/v1/sms/simple with every recipient.
// Pattern mode posts once per recipient to /ws/v1/sms/pattern. Authentication
// is the Api-Key header; username/password login is not used.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/ccfos/nightingale/v6/models"
	"github.com/google/uuid"
)

const (
	farazSMSDefaultBaseURL = "https://api.farazsms.com"
	farazSMSSimplePath     = "/ws/v1/sms/simple"
	farazSMSPatternPath    = "/ws/v1/sms/pattern"
	farazSMSNumberFormat   = "english"
	farazSMSModeSimple     = "simple"
	farazSMSModePattern    = "pattern"
)

type FarazSMSProvider struct{}

func (*FarazSMSProvider) Ident() string { return models.FarazSMS }

func (*FarazSMSProvider) Check(c *models.NotifyChannelConfig) error {
	if c == nil || c.RequestType != models.RequestTypeFarazSMS {
		return errors.New("farazsms provider requires request_type: farazsms")
	}
	if c.RequestConfig == nil || c.RequestConfig.FarazSMSRequestConfig == nil {
		return errors.New("farazsms request config cannot be nil")
	}
	return validateFarazSMSConfig(c.RequestConfig.FarazSMSRequestConfig, true)
}

func validateFarazSMSConfig(c *models.FarazSMSRequestConfig, allowVars bool) error {
	variable := func(v string) bool { return allowVars && strings.Contains(v, "{{") }
	if !variable(c.ApiKey) && strings.TrimSpace(c.ApiKey) == "" {
		return errors.New("Faraz SMS API key is required")
	}
	if !variable(c.LineNumber) && strings.TrimSpace(c.LineNumber) == "" {
		return errors.New("Faraz SMS line number is required")
	}
	mode := strings.TrimSpace(c.Mode)
	if !variable(c.Mode) && mode != "" && mode != farazSMSModeSimple && mode != farazSMSModePattern {
		return errors.New("Faraz SMS mode must be simple or pattern")
	}
	if mode == farazSMSModePattern && !variable(c.PatternCode) && strings.TrimSpace(c.PatternCode) == "" {
		return errors.New("Faraz SMS pattern code is required in pattern mode")
	}
	if err := checkAPIURL("Faraz SMS base", c.BaseURL); err != nil {
		return err
	}
	return checkNativeRetry("Faraz SMS", &c.NativeNetworkConfig)
}

func expandFarazSMSConfig(c models.FarazSMSRequestConfig) (*models.FarazSMSRequestConfig, error) {
	fields := []*string{&c.ApiKey, &c.LineNumber, &c.Mode, &c.PatternCode, &c.BaseURL}
	for _, field := range fields {
		v, err := expandUserVars(strings.TrimSpace(*field))
		if err != nil {
			return nil, err
		}
		*field = v
	}
	if err := validateFarazSMSConfig(&c, false); err != nil {
		return nil, err
	}
	return &c, nil
}

func farazSMSPatternMode(c *models.FarazSMSRequestConfig) bool {
	return strings.TrimSpace(c.Mode) == farazSMSModePattern
}

func farazSMSBaseURL(c *models.FarazSMSRequestConfig) string {
	base := strings.TrimRight(strings.TrimSpace(c.BaseURL), "/")
	if base == "" {
		return farazSMSDefaultBaseURL
	}
	return base
}

type farazSMSSimpleRequest struct {
	Text         string   `json:"text"`
	Recipients   []string `json:"recipients"`
	LineNumber   string   `json:"line_number"`
	NumberFormat string   `json:"number_format"`
}

type farazSMSPatternRequest struct {
	Code         string            `json:"code"`
	Attributes   map[string]string `json:"attributes"`
	Recipient    string            `json:"recipient"`
	LineNumber   string            `json:"line_number"`
	NumberFormat string            `json:"number_format"`
}

type farazSMSResponse struct {
	Status  string          `json:"status"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data"`
}

func (p *FarazSMSProvider) Notify(ctx context.Context, req *NotifyRequest) *NotifyResult {
	if req == nil {
		return &NotifyResult{Err: errors.New("Faraz SMS notify request is required")}
	}
	if err := p.Check(req.Config); err != nil {
		return &NotifyResult{Err: err}
	}
	cfg, err := expandFarazSMSConfig(*req.Config.RequestConfig.FarazSMSRequestConfig)
	if err != nil {
		return &NotifyResult{Err: err}
	}

	var recipients []string
	seen := map[string]bool{}
	for _, raw := range req.Sendtos {
		phone := strings.TrimSpace(raw)
		if phone == "" || seen[phone] {
			continue
		}
		seen[phone] = true
		recipients = append(recipients, phone)
	}
	target := strings.Join(recipients, ",")
	if len(recipients) == 0 {
		return &NotifyResult{Target: target, Err: errors.New("Faraz SMS requires at least one recipient with a phone number")}
	}

	if farazSMSPatternMode(cfg) {
		return p.notifyPattern(ctx, req, cfg, recipients, target)
	}
	return p.notifySimple(ctx, req, cfg, recipients, target)
}

func (p *FarazSMSProvider) notifySimple(ctx context.Context, req *NotifyRequest, cfg *models.FarazSMSRequestConfig, recipients []string, target string) *NotifyResult {
	text := strings.TrimSpace(tplString(req.TplContent, "content"))
	if text == "" {
		return &NotifyResult{Target: target, Err: errors.New("Faraz SMS message content cannot be empty")}
	}
	payload, err := json.Marshal(farazSMSSimpleRequest{
		Text:         text,
		Recipients:   recipients,
		LineNumber:   cfg.LineNumber,
		NumberFormat: farazSMSNumberFormat,
	})
	if err != nil {
		return &NotifyResult{Target: target, Err: err}
	}
	resp, err := sendFarazSMS(ctx, req.HttpClient, cfg, farazSMSBaseURL(cfg)+farazSMSSimplePath, payload)
	if err != nil {
		return &NotifyResult{Target: target, Err: errors.New(redactSecrets(err.Error(), cfg.ApiKey))}
	}
	return &NotifyResult{Target: target, Response: farazSMSAccepted(resp)}
}

func (p *FarazSMSProvider) notifyPattern(ctx context.Context, req *NotifyRequest, cfg *models.FarazSMSRequestConfig, recipients []string, target string) *NotifyResult {
	attrs, err := farazSMSAttributes(req)
	if err != nil {
		return &NotifyResult{Target: target, Err: err}
	}
	var results []string
	var failures []error
	for _, phone := range recipients {
		if ctx != nil && ctx.Err() != nil {
			failures = append(failures, ctx.Err())
			break
		}
		payload, err := json.Marshal(farazSMSPatternRequest{
			Code:         cfg.PatternCode,
			Attributes:   attrs,
			Recipient:    phone,
			LineNumber:   cfg.LineNumber,
			NumberFormat: farazSMSNumberFormat,
		})
		if err != nil {
			failures = append(failures, err)
			continue
		}
		resp, err := sendFarazSMS(ctx, req.HttpClient, cfg, farazSMSBaseURL(cfg)+farazSMSPatternPath, payload)
		if err != nil {
			failures = append(failures, fmt.Errorf("%s: %s", phone, redactSecrets(err.Error(), cfg.ApiKey)))
			continue
		}
		results = append(results, fmt.Sprintf("%s: %s", phone, farazSMSAccepted(resp)))
	}
	return &NotifyResult{Target: target, Response: strings.Join(results, "; "), Err: errors.Join(failures...)}
}

func farazSMSAttributes(req *NotifyRequest) (map[string]string, error) {
	attrs := map[string]string{}
	for k, v := range req.TplContent {
		if s, ok := v.(string); ok && strings.TrimSpace(k) != "" {
			attrs[k] = s
		}
	}
	for k, v := range req.CustomParams {
		if strings.TrimSpace(k) == "" {
			continue
		}
		expanded, err := expandUserVars(v)
		if err != nil {
			return nil, err
		}
		attrs[k] = expanded
	}
	return attrs, nil
}

func farazSMSAccepted(resp *nativeResponse) string {
	if resp == nil {
		return "accepted"
	}
	var v farazSMSResponse
	if err := json.Unmarshal(resp.Body, &v); err != nil || v.Status == "" {
		return "accepted"
	}
	if len(v.Data) == 0 || string(v.Data) == "null" {
		return "accepted " + v.Status
	}
	var data struct {
		ID     int64  `json:"id"`
		Status string `json:"status"`
	}
	if err := json.Unmarshal(v.Data, &data); err != nil || data.ID == 0 {
		return "accepted " + v.Status
	}
	if data.Status != "" {
		return fmt.Sprintf("accepted %d (%s)", data.ID, data.Status)
	}
	return fmt.Sprintf("accepted %d", data.ID)
}

func checkFarazSMSResponse(r *nativeResponse) (bool, error) {
	var v farazSMSResponse
	parseErr := json.Unmarshal(r.Body, &v)
	if r.StatusCode/100 == 2 {
		if parseErr != nil {
			return false, errors.New("Faraz SMS returned an invalid response")
		}
		if v.Status != "success" {
			detail := v.Message
			if detail == "" {
				detail = truncateBody(r.Body)
			}
			return false, &HTTPStatusError{StatusCode: r.StatusCode, Detail: detail}
		}
		return false, nil
	}
	detail := v.Message
	if detail == "" {
		detail = truncateBody(r.Body)
	}
	retry := r.StatusCode/100 == 5 || r.StatusCode == http.StatusTooManyRequests
	return retry, &HTTPStatusError{StatusCode: r.StatusCode, Detail: detail}
}

func sendFarazSMS(ctx context.Context, client *http.Client, cfg *models.FarazSMSRequestConfig, endpoint string, payload []byte) (*nativeResponse, error) {
	retryTimes, sleep := nativeRetrySettings(&cfg.NativeNetworkConfig)
	idempotencyKey := uuid.NewString()
	return doWithRetry(ctx, client, retryTimes, sleep,
		func(ctx context.Context) (*http.Request, error) {
			r, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
			if err != nil {
				return nil, err
			}
			r.Header.Set("Api-Key", cfg.ApiKey)
			r.Header.Set("Content-Type", "application/json")
			r.Header.Set("Accept", "application/json")
			r.Header.Set("Idempotency-Key", idempotencyKey)
			return r, nil
		}, checkFarazSMSResponse)
}
