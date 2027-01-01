package llm

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"strings"
)

// Only an explicit Responses endpoint opts in. Bare /v1 URLs keep Chat Completions.
func isResponsesURL(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && strings.HasSuffix(strings.TrimRight(u.Path, "/"), "/responses")
}

func (o *OpenAI) responsesRequest(ctx context.Context, req *GenerateRequest, stream bool) (func() (*http.Request, error), error) {
	body := make(map[string]any)
	for k, v := range o.config.ExtraBody {
		body[k] = v
	}
	delete(body, "messages")
	delete(body, "stream_options")
	delete(body, "previous_response_id")
	body["model"] = o.config.Model
	body["stream"] = stream
	// The agent owns the full history. Keep reasoning stateless between tool rounds.
	body["store"] = false
	include := []string{"reasoning.encrypted_content"}
	if extra, ok := body["include"]; ok {
		var items []string
		data, err := json.Marshal(extra)
		if err != nil || json.Unmarshal(data, &items) != nil {
			return nil, fmt.Errorf("responses: include must be a string array")
		}
		for _, v := range items {
			if v != include[0] {
				include = append(include, v)
			}
		}
	}
	body["include"] = include
	if effort, ok := body["reasoning_effort"]; ok {
		reasoning, ok := body["reasoning"].(map[string]any)
		if !ok && body["reasoning"] != nil {
			return nil, fmt.Errorf("responses: reasoning must be an object")
		}
		merged := map[string]any{"effort": effort}
		maps.Copy(merged, reasoning)
		body["reasoning"] = merged
		delete(body, "reasoning_effort")
	}
	for _, key := range []string{"max_completion_tokens", "max_tokens"} {
		if v, ok := body[key]; ok {
			if _, exists := body["max_output_tokens"]; !exists {
				body["max_output_tokens"] = v
			}
			delete(body, key)
		}
	}
	limit := req.MaxTokens
	if limit == nil {
		limit = o.config.MaxTokens
	}
	if limit != nil && *limit > 0 {
		body["max_output_tokens"] = *limit
	}
	temp := req.Temperature
	if temp == nil {
		temp = o.config.Temperature
	}
	if temp != nil {
		body["temperature"] = *temp
	}
	if req.TopP != 0 {
		body["top_p"] = req.TopP
	}
	input := make([]any, 0, len(req.Messages))
	for _, m := range req.Messages {
		if m.Role == RoleTool {
			input = append(input, map[string]string{"type": "function_call_output", "call_id": m.ToolCallID, "output": m.Content})
			continue
		}
		if m.Content != "" || len(m.ToolCalls) == 0 {
			input = append(input, map[string]string{"role": m.Role, "content": m.Content})
		}
		for _, tc := range m.ToolCalls {
			for _, item := range tc.ResponsesReasoning {
				input = append(input, item)
			}
			input = append(input, map[string]string{"type": "function_call", "call_id": tc.ID, "name": tc.Name, "arguments": tc.Arguments})
		}
	}
	body["input"] = input
	var tools []any
	for _, t := range req.Tools {
		schema := t.Parameters
		if schema == nil {
			schema = map[string]any{"type": "object", "properties": map[string]any{}}
		}
		tools = append(tools, map[string]any{"type": "function", "name": t.Name, "description": t.Description, "parameters": schema, "strict": false})
	}
	delete(body, "tools")
	if len(tools) > 0 {
		body["tools"] = tools
	}
	data, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	return func() (*http.Request, error) {
		return http.NewRequestWithContext(ctx, "POST", o.config.BaseURL, bytes.NewReader(data))
	}, nil
}

type responsesResult struct {
	Status     string
	Output     []json.RawMessage
	Error      *struct{ Message string }
	Incomplete struct{ Reason string } `json:"incomplete_details"`
	Usage      *struct {
		Input   int `json:"input_tokens"`
		Output  int `json:"output_tokens"`
		Total   int `json:"total_tokens"`
		Details struct {
			Cached int `json:"cached_tokens"`
		} `json:"input_tokens_details"`
	}
}

// Use only the terminal snapshot for function calls. Never execute partial arguments.
func (r responsesResult) result() (*GenerateResponse, error) {
	if r.Error != nil {
		return nil, fmt.Errorf("responses: %s", r.Error.Message)
	}
	out := &GenerateResponse{FinishReason: "stop"}
	switch {
	case r.Status == "completed":
	case r.Status == "incomplete" && r.Incomplete.Reason == "max_output_tokens":
		out.FinishReason = "length"
	default:
		return nil, fmt.Errorf("responses: unexpected status %q (%s)", r.Status, r.Incomplete.Reason)
	}
	if u := r.Usage; u != nil {
		out.Usage = &Usage{PromptTokens: u.Input, CompletionTokens: u.Output, TotalTokens: u.Total, CachedTokens: u.Details.Cached}
	}
	var pending []json.RawMessage
	for _, raw := range r.Output {
		var item struct {
			Type, Name, Arguments, Status string
			CallID                        string `json:"call_id"`
			Encrypted                     string `json:"encrypted_content"`
			Content                       []struct{ Text, Refusal string }
			Summary                       []struct{ Text string }
		}
		if err := json.Unmarshal(raw, &item); err != nil {
			return nil, err
		}
		switch item.Type {
		case "message":
			for _, p := range item.Content {
				out.Content += p.Text + p.Refusal
			}
		case "reasoning":
			for _, s := range item.Summary {
				out.ReasoningContent += s.Text
			}
			if item.Encrypted != "" {
				pending = append(pending, raw)
			}
		case "function_call":
			if r.Status != "completed" {
				continue
			}
			var args map[string]any
			if (item.Status != "" && item.Status != "completed") || item.CallID == "" || item.Name == "" || json.Unmarshal([]byte(item.Arguments), &args) != nil || args == nil {
				return nil, fmt.Errorf("responses: invalid function call %q", item.Name)
			}
			out.ToolCalls = append(out.ToolCalls, ToolCall{ID: item.CallID, Name: item.Name, Arguments: item.Arguments, ResponsesReasoning: pending})
			pending = nil
			out.FinishReason = "tool_calls"
		}
	}
	return out, nil
}

func (o *OpenAI) generateResponses(ctx context.Context, req *GenerateRequest) (*GenerateResponse, error) {
	build, err := o.responsesRequest(ctx, req, false)
	if err != nil {
		return nil, err
	}
	data, err := doHTTPWithRetry(ctx, o.client, "OpenAI", build, o.setHeaders)
	if err != nil {
		return nil, err
	}
	var r responsesResult
	if err = json.Unmarshal(data, &r); err != nil {
		return nil, err
	}
	return r.result()
}

func (o *OpenAI) streamResponses(ctx context.Context, req *GenerateRequest) (<-chan StreamChunk, error) {
	build, err := o.responsesRequest(ctx, req, true)
	if err != nil {
		return nil, err
	}
	resp, err := doHTTPStreamWithRetry(ctx, o.client, "OpenAI", build, o.setHeaders)
	if err != nil {
		return nil, err
	}
	ch := make(chan StreamChunk, 16)
	go func() {
		defer close(ch)
		defer resp.Body.Close()
		send := func(c StreamChunk) bool {
			select {
			case ch <- c:
				return true
			case <-ctx.Done():
				// Signal cancellation to active readers without blocking abandoned streams.
				select {
				case ch <- StreamChunk{Error: ctx.Err()}:
				default:
				}
				return false
			}
		}
		if err := readResponses(resp.Body, send); err != nil {
			send(StreamChunk{Error: err})
		}
	}()
	return ch, nil
}

func readResponses(reader io.Reader, send func(StreamChunk) bool) error {
	scanner := bufio.NewScanner(reader)
	scanner.Buffer(make([]byte, 64*1024), 32<<20)
	var sentText, sentReasoning, sawArguments bool
	for scanner.Scan() {
		line, ok := strings.CutPrefix(scanner.Text(), "data:")
		if !ok {
			continue
		}
		var event struct {
			Type, Message string
			Delta         json.RawMessage
			Response      responsesResult
		}
		if err := json.Unmarshal([]byte(line), &event); err != nil {
			return fmt.Errorf("responses stream: %w", err)
		}
		switch event.Type {
		case "response.output_text.delta", "response.refusal.delta", "response.reasoning_summary_text.delta":
			var delta string
			if err := json.Unmarshal(event.Delta, &delta); err != nil {
				return err
			}
			if delta == "" {
				continue
			}
			if event.Type == "response.reasoning_summary_text.delta" {
				sentReasoning = true
				if !send(StreamChunk{Reasoning: delta}) {
					return nil
				}
			} else {
				sentText = true
				if !send(StreamChunk{Content: delta}) {
					return nil
				}
			}
		case "response.function_call_arguments.delta":
			sawArguments = true
		case "error":
			return fmt.Errorf("responses stream: %s", event.Message)
		case "response.failed", "response.incomplete", "response.completed":
			if event.Type != "response."+event.Response.Status {
				return fmt.Errorf("responses stream: %s with status %q", event.Type, event.Response.Status)
			}
			out, err := event.Response.result()
			if err != nil {
				return err
			}
			if sawArguments && event.Response.Status == "completed" && len(out.ToolCalls) == 0 {
				return fmt.Errorf("responses stream: missing final function call")
			}
			if !sentReasoning && out.ReasoningContent != "" && !send(StreamChunk{Reasoning: out.ReasoningContent}) {
				return nil
			}
			if !sentText && out.Content != "" && !send(StreamChunk{Content: out.Content}) {
				return nil
			}
			if len(out.ToolCalls) > 0 && !send(StreamChunk{ToolCalls: out.ToolCalls}) {
				return nil
			}
			send(StreamChunk{Usage: out.Usage, FinishReason: out.FinishReason, Done: true})
			return nil
		}
	}
	if err := scanner.Err(); err != nil {
		return err
	}
	return fmt.Errorf("responses stream: %w", io.ErrUnexpectedEOF)
}
