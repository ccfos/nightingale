package llm

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// toolLoopMessages is a tool loop two iterations deep: the user question, one
// assistant tool-call turn with its result, and a second one with two
// parallel results.
func toolLoopMessages() []Message {
	return []Message{
		{Role: RoleSystem, Content: "sys"},
		{Role: RoleUser, Content: "inspect CPU"},
		{Role: RoleAssistant, ToolCalls: []ToolCall{{ID: "c1", Name: "lookup", Arguments: `{}`}}},
		{Role: RoleTool, ToolCallID: "c1", ToolName: "lookup", Content: "host-1"},
		{Role: RoleAssistant, ThinkingBlocks: []ThinkingBlock{{Type: "thinking", Thinking: "two hosts", Signature: "s"}},
			ToolCalls: []ToolCall{{ID: "c2", Name: "query", Arguments: `{}`}, {ID: "c3", Name: "query", Arguments: `{}`}}},
		{Role: RoleTool, ToolCallID: "c2", ToolName: "query", Content: "90%"},
		{Role: RoleTool, ToolCallID: "c3", ToolName: "query", Content: "10%"},
	}
}

func cacheMarked(b claudeContentBlock) bool { return b.CacheControl != nil }

func TestClaudeConvertRequest_CacheBreakpoints(t *testing.T) {
	c := &Claude{config: &Config{Model: "m"}}
	tools := []ToolDefinition{{Name: "lookup"}, {Name: "query"}}

	req := c.convertRequest(&GenerateRequest{Messages: toolLoopMessages(), Tools: tools})

	require.Nil(t, req.Tools[0].CacheControl)
	require.Equal(t, ephemeralCache, req.Tools[1].CacheControl, "last tool caches the tool list")
	require.Equal(t, ephemeralCache, req.System[0].CacheControl, "system prompt is a breakpoint")
	// user / assistant / user(tool_result) / assistant / user(2 tool_results)
	require.Len(t, req.Messages, 5)
	last := req.Messages[4].Content
	require.False(t, cacheMarked(last[0]))
	require.True(t, cacheMarked(last[1]), "last block of the last user message")
	prev := req.Messages[2].Content
	require.True(t, cacheMarked(prev[len(prev)-1]), "previous request's breakpoint position")
	require.False(t, cacheMarked(req.Messages[0].Content[0]), "at most 4 breakpoints")
	for _, b := range req.Messages[3].Content {
		require.False(t, cacheMarked(b), "assistant blocks (thinking included) are never marked")
	}

	raw, err := json.Marshal(req)
	require.NoError(t, err)
	require.Equal(t, 4, strings.Count(string(raw), `"cache_control"`), "Anthropic allows at most 4 breakpoints")
}

func TestClaudeConvertRequest_SkipsEmptyTextForBreakpoint(t *testing.T) {
	c := &Claude{config: &Config{Model: "m"}}

	req := c.convertRequest(&GenerateRequest{Messages: []Message{
		{Role: RoleUser, Content: "first"},
		{Role: RoleAssistant, Content: "ok"},
		{Role: RoleUser, Content: ""},
	}})

	require.Empty(t, req.System, "no system block without a system message")
	require.Nil(t, req.Messages[2].Content[0].CacheControl, "the API rejects cache_control on empty text")
	require.Equal(t, ephemeralCache, req.Messages[0].Content[0].CacheControl)
}

func TestClaudeGenerateStream_ReportsCacheUsage(t *testing.T) {
	sse := strings.Join([]string{
		`data: {"type":"message_start","message":{"usage":{"input_tokens":12,"cache_creation_input_tokens":100,"cache_read_input_tokens":3000,"output_tokens":1}}}`,
		`data: {"type":"content_block_delta","delta":{"type":"text_delta","text":"ok"}}`,
		`data: {"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":42}}`,
		`data: {"type":"message_stop"}`,
	}, "\n\n") + "\n\n"
	srv, _ := providerHTTPServer(t, http.StatusOK, sse)
	client, err := NewClaude(&Config{Model: "claude-test", BaseURL: srv.URL}, srv.Client())
	require.NoError(t, err)

	ch, err := client.GenerateStream(context.Background(), &GenerateRequest{Messages: []Message{UserMessage("hi")}})
	require.NoError(t, err)
	var last StreamChunk
	for chunk := range ch {
		require.NoError(t, chunk.Error)
		last = chunk
	}

	require.True(t, last.Done)
	require.Equal(t, &Usage{
		PromptTokens: 3112, CompletionTokens: 42, TotalTokens: 3154, CachedTokens: 3000, CacheWriteTokens: 100,
	}, last.Usage)
}

func TestOpenAIUsage_CachedTokenFields(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want int
	}{
		{"openai details", `{"prompt_tokens":100,"prompt_tokens_details":{"cached_tokens":80}}`, 80},
		{"deepseek hit tokens", `{"prompt_tokens":100,"prompt_cache_hit_tokens":64,"prompt_cache_miss_tokens":36}`, 64},
		{"moonshot top level", `{"prompt_tokens":100,"cached_tokens":50}`, 50},
		{"not reported", `{"prompt_tokens":100}`, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var u openAIUsage
			require.NoError(t, json.Unmarshal([]byte(tc.raw), &u))

			got := u.toUsage()

			require.Equal(t, 100, got.PromptTokens)
			require.Equal(t, tc.want, got.CachedTokens)
		})
	}
}

func TestOpenAIStream_UsageChunkReachesDone(t *testing.T) {
	sse := `data: {"choices":[{"delta":{"content":"ok"},"finish_reason":"stop"}]}` + "\n\n" +
		`data: {"choices":[],"usage":{"prompt_tokens":2000,"completion_tokens":5,"total_tokens":2005,"prompt_tokens_details":{"cached_tokens":1920}}}` + "\n\n" +
		"data: [DONE]\n\n"

	chunks := runOpenAIStream(t, sse)

	last := chunks[len(chunks)-1]
	require.True(t, last.Done)
	require.Equal(t, &Usage{PromptTokens: 2000, CompletionTokens: 5, TotalTokens: 2005, CachedTokens: 1920}, last.Usage)
}

// streamOptionsServer answers SSE and records each request body. When reject is
// set it fails any request that carries stream_options, like a strict schema.
func streamOptionsServer(t *testing.T, reject bool) (*httptest.Server, *[]map[string]any) {
	t.Helper()
	var bodies []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var m map[string]any
		_ = json.Unmarshal(raw, &m)
		bodies = append(bodies, m)
		if _, has := m["stream_options"]; has && reject {
			w.WriteHeader(http.StatusUnprocessableEntity)
			_, _ = w.Write([]byte(`{"detail":[{"type":"extra_forbidden","loc":["body","stream_options"],"msg":"Extra inputs are not permitted"}]}`))
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte(`data: {"choices":[{"delta":{"content":"ok"}}]}` + "\n\ndata: [DONE]\n\n"))
	}))
	t.Cleanup(srv.Close)
	return srv, &bodies
}

func drainContent(t *testing.T, ch <-chan StreamChunk) string {
	t.Helper()
	var sb strings.Builder
	for c := range ch {
		require.NoError(t, c.Error)
		sb.WriteString(c.Content)
	}
	return sb.String()
}

func TestOpenAIGenerateStream_AsksForUsage(t *testing.T) {
	srv, bodies := streamOptionsServer(t, false)
	o := &OpenAI{config: &Config{Model: "qwen-max", BaseURL: srv.URL}, client: srv.Client()}

	ch, err := o.GenerateStream(context.Background(), &GenerateRequest{Messages: []Message{UserMessage("hi")}})

	require.NoError(t, err)
	require.Equal(t, "ok", drainContent(t, ch))
	require.Len(t, *bodies, 1)
	require.Equal(t, map[string]any{"include_usage": true}, (*bodies)[0]["stream_options"])
}

func TestOpenAIGenerateStream_DropsRejectedStreamOptions(t *testing.T) {
	srv, bodies := streamOptionsServer(t, true)
	o := &OpenAI{config: &Config{Model: "mistral-large", BaseURL: srv.URL}, client: srv.Client()}

	ch, err := o.GenerateStream(context.Background(), &GenerateRequest{Messages: []Message{UserMessage("hi")}})
	require.NoError(t, err)
	require.Equal(t, "ok", drainContent(t, ch))
	// The next stream on the same client skips the field instead of failing first.
	ch, err = o.GenerateStream(context.Background(), &GenerateRequest{Messages: []Message{UserMessage("again")}})
	require.NoError(t, err)
	require.Equal(t, "ok", drainContent(t, ch))

	require.Len(t, *bodies, 3, "one rejected request, then one retry and one direct request")
	require.Contains(t, (*bodies)[0], "stream_options")
	require.NotContains(t, (*bodies)[1], "stream_options")
	require.NotContains(t, (*bodies)[2], "stream_options")
}

func TestOpenAIGenerateStream_KeepsCustomStreamOptions(t *testing.T) {
	srv, bodies := streamOptionsServer(t, false)
	custom := map[string]any{"include_usage": false}
	o := &OpenAI{config: &Config{Model: "qwen-max", BaseURL: srv.URL, ExtraBody: map[string]any{"stream_options": custom}}, client: srv.Client()}

	ch, err := o.GenerateStream(context.Background(), &GenerateRequest{Messages: []Message{UserMessage("hi")}})

	require.NoError(t, err)
	require.Equal(t, "ok", drainContent(t, ch))
	require.Equal(t, custom, (*bodies)[0]["stream_options"])
}
