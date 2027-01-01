package llm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestResponsesToolRoundTrip(t *testing.T) {
	const result = `{"status":"completed","output":[{"type":"reasoning","id":"rs_1","summary":[],"encrypted_content":"opaque"},{"type":"function_call","id":"fc_1","call_id":"call_1","name":"lookup","arguments":"{}"}],"usage":{"input_tokens":8,"output_tokens":4,"total_tokens":12,"input_tokens_details":{"cached_tokens":3}}}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
			return
		}
		if r.URL.Path != "/v1/responses" || r.Header.Get("Authorization") != "Bearer test" || body["store"] != false || body["model"] != "test" || body["max_output_tokens"] != float64(512) {
			t.Errorf("request: %v", body)
		}
		for _, k := range []string{"messages", "reasoning_effort", "stream_options", "max_tokens"} {
			if _, ok := body[k]; ok {
				t.Errorf("unexpected %s", k)
			}
		}
		if body["reasoning"].(map[string]any)["effort"] != "low" || body["tools"].([]any)[0].(map[string]any)["name"] != "lookup" {
			t.Error(body)
		}
		if body["stream"] == true {
			fmt.Fprint(w, "data: "+`{"type":"response.function_call_arguments.delta","delta":"{"}`+"\n")
			fmt.Fprintf(w, "data: {\"type\":\"response.completed\",\"response\":%s}\n\n", result)
			return
		}
		input := body["input"].([]any)
		if len(input) != 4 || input[1].(map[string]any)["encrypted_content"] != "opaque" || input[2].(map[string]any)["call_id"] != "call_1" || input[3].(map[string]any)["type"] != "function_call_output" || input[3].(map[string]any)["output"] != "ok" {
			t.Errorf("replay: %v", input)
		}
		fmt.Fprint(w, `{"status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":"answer"}]}]}`)
	}))
	defer srv.Close()
	cfg := &Config{BaseURL: srv.URL + "/v1/responses?api-version=test", APIKey: "test", Model: "test", ExtraBody: map[string]any{"reasoning_effort": "low"}}
	client, err := NewOpenAI(cfg, srv.Client())
	if err != nil {
		t.Fatal(err)
	}
	limit := 512
	req := &GenerateRequest{Messages: []Message{{Role: RoleUser, Content: "lookup"}}, Tools: []ToolDefinition{{Name: "lookup"}}, MaxTokens: &limit}
	chunks, err := client.GenerateStream(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	var calls []ToolCall
	var last StreamChunk
	for c := range chunks {
		if c.Error != nil {
			t.Fatal(c.Error)
		}
		calls = append(calls, c.ToolCalls...)
		last = c
	}
	if len(calls) != 1 || calls[0].ID != "call_1" || !last.Done || last.Usage == nil || last.Usage.CachedTokens != 3 || last.Usage.TotalTokens != 12 {
		t.Fatalf("%+v %+v", calls, last)
	}
	req.Messages = append(req.Messages, Message{Role: RoleAssistant, ToolCalls: calls}, Message{Role: RoleTool, ToolCallID: calls[0].ID, Content: "ok"})
	out, err := client.Generate(context.Background(), req)
	if err != nil || out.Content != "answer" || cfg.ExtraBody["reasoning_effort"] != "low" {
		t.Fatalf("%+v %v", out, err)
	}
}

func TestResponsesStream(t *testing.T) {
	const delta = `data: {"type":"response.output_text.delta","delta":"hi"}` + "\n\n"
	for _, tc := range []struct {
		event   string
		wantErr bool
		finish  string
	}{
		{`{"type":"response.completed","response":{"status":"completed","output":[{"type":"message","content":[{"text":"hi"}]}]}}`, false, "stop"},
		{`{"type":"response.incomplete","response":{"status":"incomplete","incomplete_details":{"reason":"max_output_tokens"},"output":[{"type":"function_call","arguments":"{"}]}}`, false, "length"},
		{`{"type":"response.failed","response":{"status":"failed","error":{"message":"failed"}}}`, true, ""},
		{`{"type":"response.failed","response":{"status":"completed","output":[{"type":"function_call","call_id":"c","name":"tool","arguments":"{}"}]}}`, true, ""},
		{`{"type":"response.completed","response":{"status":"completed","output":[{"type":"function_call","status":"incomplete","call_id":"c","name":"tool","arguments":"{}"}]}}`, true, ""},
		{`{"type":`, true, ""},
		{`{"type":"error","message":"bad request"}`, true, ""},
		{`{"type":"response.output_item.done","item":{"type":"function_call","arguments":"{}"}}`, true, ""},
		{`{"type":"response.completed","response":{"status":"completed","output":[{"type":"function_call","name":"lookup","call_id":"c","arguments":"{"}]}}`, true, ""},
	} {
		var text, finish string
		err := readResponses(strings.NewReader(delta+"data: "+tc.event+"\n\n"), func(c StreamChunk) bool {
			if len(c.ToolCalls) > 0 {
				t.Fatal("partial call emitted")
			}
			text += c.Content
			finish = c.FinishReason
			return true
		})
		if (err != nil) != tc.wantErr || text != "hi" || finish != tc.finish {
			t.Errorf("%s: %q %s %v", tc.event, text, finish, err)
		}
	}
}

func TestResponsesOptIn(t *testing.T) {
	for _, u := range []string{"https://example.org/v1", "https://example.org/v1/chat/completions?next=/responses", "https://example.org/responses/test"} {
		if isResponsesURL(u) {
			t.Error(u)
		}
	}
}

func TestResponsesStreamCancellation(t *testing.T) {
	for _, timeout := range []bool{false, true} {
		t.Run(fmt.Sprintf("timeout=%t", timeout), func(t *testing.T) {
			disconnected := make(chan struct{})
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				defer close(disconnected)
				fmt.Fprint(w, `data: {"type":"response.function_call_arguments.delta","delta":"{"}`+"\n\n")
				w.(http.Flusher).Flush()
				<-r.Context().Done()
			}))
			defer srv.Close()
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			client, err := NewOpenAI(&Config{BaseURL: srv.URL + "/responses"}, srv.Client())
			if err != nil {
				t.Fatal(err)
			}
			stream, err := client.GenerateStream(ctx, &GenerateRequest{})
			if err != nil {
				t.Fatal(err)
			}
			want := context.DeadlineExceeded
			if !timeout {
				cancel()
				want = context.Canceled
			}
			var got error
			for c := range stream {
				if len(c.ToolCalls) > 0 || c.Done {
					t.Errorf("unexpected chunk %+v", c)
				}
				got = c.Error
			}
			if !errors.Is(got, want) {
				t.Fatalf("got %v want %v", got, want)
			}
			select {
			case <-disconnected:
			case <-time.After(time.Second):
				t.Fatal("gateway still connected")
			}
		})
	}
}

func TestResponsesMissingFinalCall(t *testing.T) {
	err := readResponses(strings.NewReader(`data: {"type":"response.function_call_arguments.delta","delta":"{"}

data: {"type":"response.completed","response":{"status":"completed","output":[]}}

`), func(c StreamChunk) bool { t.Fatalf("unexpected chunk: %+v", c); return false })
	if err == nil {
		t.Fatal("accepted missing function call")
	}
}

func TestOpenAILegacyStreamEndpoints(t *testing.T) {
	for _, path := range []string{"/v1", "/v1/chat/completions"} {
		t.Run(path, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var body map[string]any
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Error(err)
					return
				}
				if r.URL.Path != "/v1/chat/completions" || body["messages"] == nil || body["stream"] != true || body["input"] != nil || body["store"] != nil {
					t.Errorf("legacy stream %s: %v", r.URL, body)
				}
				fmt.Fprint(w, `data: {"choices":[{"delta":{"content":"ok"},"finish_reason":"stop"}]}

data: [DONE]

`)
			}))
			defer srv.Close()
			client, err := NewOpenAI(&Config{BaseURL: srv.URL + path}, srv.Client())
			if err != nil {
				t.Fatal(err)
			}
			stream, err := client.GenerateStream(context.Background(), &GenerateRequest{Messages: []Message{{Role: RoleUser, Content: "Hi"}}})
			if err != nil {
				t.Fatal(err)
			}
			var text string
			for c := range stream {
				if c.Error != nil {
					t.Fatal(c.Error)
				}
				text += c.Content
			}
			if text != "ok" {
				t.Fatalf("text: %q", text)
			}
		})
	}
}
