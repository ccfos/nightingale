package aiagent

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/ccfos/nightingale/v6/aiagent/llm"
	"github.com/stretchr/testify/require"
)

func TestResponsesNativeToolLoop(t *testing.T) {
	for _, effort := range []string{"none", "low"} {
		t.Run(effort, func(t *testing.T) {
			const tool = "query_cpu_fixture"
			const args = `{"host":"web"}`
			const result = `{"cpu":95}`
			const call = `{"type":"function_call","name":"query_cpu_fixture","call_id":"c1","arguments":"{\"host\":\"web\"}"}`
			var summary, reasoning string
			if effort == "low" {
				summary = "Check CPU"
				reasoning = `{"type":"reasoning","id":"rs1","encrypted_content":"opaque","summary":[{"type":"summary_text","text":"Check CPU"}]},`
			}
			registerRunTestTool(t, tool, func(_ context.Context, _ *ToolDeps, params map[string]any, _ map[string]string) (string, error) {
				if params["host"] != "web" {
					t.Errorf("arguments: %v", params)
				}
				return result, nil
			})
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var body struct {
					Input     []map[string]any
					Tools     []map[string]any
					Store     *bool
					Stream    bool
					Include   []string
					Reasoning struct{ Effort, Summary string }
				}
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Error(err)
					return
				}
				if len(body.Input) == 0 {
					t.Error("missing input")
					return
				}
				if r.URL.Path != "/v1/responses" || !body.Stream || body.Store == nil || *body.Store ||
					body.Reasoning.Effort != effort || body.Reasoning.Summary != "auto" ||
					len(body.Include) != 1 || body.Include[0] != "reasoning.encrypted_content" || len(body.Tools) != 1 || body.Tools[0]["name"] != tool {
					t.Errorf("request: %+v", body)
				}
				w.Header().Set("Content-Type", "text/event-stream")
				if len(body.Input) == 1 {
					if summary != "" {
						fmt.Fprint(w, `data: {"type":"response.reasoning_summary_text.delta","delta":"Check CPU"}`+"\n\n")
					}
					fmt.Fprint(w, `data: {"type":"response.function_call_arguments.delta","item_id":"fc1","delta":"{\"host\":"}

data: {"type":"response.function_call_arguments.delta","item_id":"fc1","delta":"\"web\"}"}

`)
					fmt.Fprintf(w, `data: {"type":"response.completed","response":{"status":"completed","output":[%s%s]}}`+"\n\n", reasoning, call)
					return
				}
				input := body.Input[1:]
				if summary != "" && len(input) > 0 {
					if input[0]["encrypted_content"] != "opaque" || input[0]["id"] != "rs1" {
						t.Errorf("missing reasoning: %v", input)
					}
					input = input[1:]
				}
				if len(input) != 2 || input[0]["type"] != "function_call" || input[0]["arguments"] != args || input[0]["call_id"] != "c1" ||
					input[1]["type"] != "function_call_output" || input[1]["call_id"] != "c1" || input[1]["output"] != result {
					t.Errorf("replay: %v", input)
				}
				fmt.Fprint(w, `data: {"type":"response.output_text.delta","delta":"CPU "}

data: {"type":"response.output_text.delta","delta":"95%"}

data: {"type":"response.completed","response":{"status":"completed","output":[{"type":"message","content":[{"text":"CPU 95%"}]}]}}

`)
			}))
			defer srv.Close()
			client, err := llm.NewOpenAI(&llm.Config{BaseURL: srv.URL + "/v1/responses", Model: "fixture", ExtraBody: map[string]any{"reasoning_effort": effort, "reasoning": map[string]any{"summary": "auto"}}}, srv.Client())
			require.NoError(t, err)
			agent := NewAgent(&AgentConfig{}, WithLLMClient(client))
			stream := make(chan *StreamChunk, 32)
			resp := agent.runNativeLoop(context.Background(), &AgentRequest{}, []ChatMessage{{Role: "user", Content: "Check web CPU"}}, []llm.ToolDefinition{{Name: tool}}, &ToolLoopConfig{MaxIterations: 2, StreamChan: stream})
			close(stream)
			require.True(t, resp.Success, resp.Error)
			require.Equal(t, 2, resp.Iterations)
			require.Len(t, resp.Steps, 1)
			require.Equal(t, "CPU 95%", resp.Content)
			var thinking string
			for c := range stream {
				if c.Type == StreamTypeThinking {
					thinking += c.Delta
				}
			}
			require.Equal(t, summary, thinking)
		})
	}
}
