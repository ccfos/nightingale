package router

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/ccfos/nightingale/v6/aiagent"
	"github.com/ccfos/nightingale/v6/aiagent/chat"
	"github.com/ccfos/nightingale/v6/aiagent/llm"
	"github.com/ccfos/nightingale/v6/models"
)

// recordingLLM replays scripted stream rounds and records every request.
type recordingLLM struct {
	rounds [][]llm.StreamChunk
	reqs   []*llm.GenerateRequest
}

func (r *recordingLLM) Name() string { return "recording" }

func (r *recordingLLM) Generate(context.Context, *llm.GenerateRequest) (*llm.GenerateResponse, error) {
	panic("the chat path streams")
}

func (r *recordingLLM) GenerateStream(_ context.Context, req *llm.GenerateRequest) (<-chan llm.StreamChunk, error) {
	var chunks []llm.StreamChunk
	if n := len(r.reqs); n < len(r.rounds) {
		chunks = r.rounds[n]
	}
	r.reqs = append(r.reqs, req)
	out := make(chan llm.StreamChunk, len(chunks)+1)
	for _, c := range chunks {
		out <- c
	}
	out <- llm.StreamChunk{Done: true}
	close(out)
	return out, nil
}

// runChatTurn runs one turn the way processAssistantMessage does (same agent
// configuration, same transcript collection, same history assembly) and
// returns the history to persist.
func runChatTurn(t *testing.T, fake *recordingLLM, skillsDir string, history []aiagent.ChatMessage, actionKey, query string, pageActions []models.AssistantPageAction) []aiagent.ChatMessage {
	t.Helper()
	handler, ok := chat.Lookup(actionKey)
	if !ok {
		t.Fatalf("no handler for %s", actionKey)
	}
	chatReq := &chat.AIChatRequest{ActionKey: actionKey, UserInput: query, Context: map[string]interface{}{"busi_group_id": float64(3)}, Language: "zh_CN"}
	prompt := handler.BuildPrompt(chatReq) + chat.LanguageDirective("zh_CN") + chat.ContextDump(chatReq.Context)
	agent := aiagent.NewAgent(&aiagent.AgentConfig{
		Tools:              aiagent.GetBuiltinToolDefs(handler.SelectTools(chatReq)),
		Stream:             true,
		SystemInstructions: chat.SystemInstructions,
		UserPromptRendered: prompt,
		GuidedFollowup:     true,
		Skills:             &aiagent.SkillConfig{},
	}, aiagent.WithLLMClient(fake), aiagent.WithToolDeps(&aiagent.ToolDeps{}))
	agent.InitSkills(skillsDir)

	streamChan := make(chan *aiagent.StreamChunk, 100)
	if _, err := agent.Run(context.Background(), &aiagent.AgentRequest{
		Params: map[string]string{"lang": "zh_CN"}, History: history, PageActions: pageActions, StreamChan: streamChan,
	}); err != nil {
		t.Fatal(err)
	}
	var turnMsgs []aiagent.ChatMessage
	var final string
	for chunk := range streamChan {
		switch chunk.Type {
		case aiagent.StreamTypeTranscript:
			turnMsgs = append(turnMsgs, chunk.Transcript...)
		case aiagent.StreamTypeDone:
			final = chunk.Content
		case aiagent.StreamTypeError:
			t.Fatalf("agent error: %s", chunk.Error)
		}
	}
	newHistory := assembleTurnHistory(history, query, turnMsgs, final)
	// Persist and reload exactly as the router does between turns.
	blob, err := json.Marshal(aiagent.TranscriptEnvelope{SchemaVersion: aiagent.TranscriptSchemaVersion, Messages: newHistory})
	if err != nil {
		t.Fatal(err)
	}
	var env aiagent.TranscriptEnvelope
	if err := json.Unmarshal(blob, &env); err != nil {
		t.Fatal(err)
	}
	return env.Messages
}

// TestChatTurns_RequestPrefixSurvivesTurnBoundary is the prompt-cache
// regression test: the last request of a turn must be a prefix of the first
// request of the next turn (same tools, same system prompt, same messages),
// across an action switch, a skill loaded mid-turn and page actions. Providers
// cache the request prefix, so any difference here re-bills the conversation.
func TestChatTurns_RequestPrefixSurvivesTurnBoundary(t *testing.T) {
	skillsDir := t.TempDir()
	skillDir := filepath.Join(skillsDir, "prefix-skill")
	if err := os.MkdirAll(skillDir, 0o755); err != nil {
		t.Fatal(err)
	}
	// get_dashboard_data is a real builtin outside the general_chat set, so
	// loading the skill changes the tool list mid-turn.
	md := "---\nname: prefix-skill\ndescription: analyze a dashboard\nbuiltin_tools:\n  - get_dashboard_data\n---\nworkflow body"
	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte(md), 0o644); err != nil {
		t.Fatal(err)
	}
	pageActions := []models.AssistantPageAction{{Name: "set_metric_query", Description: "Fill PromQL.", InputSchema: []byte(`{"type":"object"}`)}}
	fake := &recordingLLM{rounds: [][]llm.StreamChunk{
		// turn 1 (creation): load the skill, then answer
		{{ToolCalls: []llm.ToolCall{{ID: "c1", Name: "load_skill", Arguments: `{"name":"prefix-skill"}`}}}},
		{{Content: "第一轮回答"}},
		// turn 2 (general_chat): answer directly
		{{Content: "第二轮回答"}},
	}}

	history := runChatTurn(t, fake, skillsDir, nil, "creation", "新建一个 CPU 告警", pageActions)
	runChatTurn(t, fake, skillsDir, history, "general_chat", "再看看内存", pageActions)

	if len(fake.reqs) != 3 {
		t.Fatalf("requests = %d, want 3", len(fake.reqs))
	}
	last, next := fake.reqs[1], fake.reqs[2]
	if !reflect.DeepEqual(last.Tools, next.Tools) {
		t.Fatalf("tool list changed across the turn boundary:\n%v\n%v", toolNames(last.Tools), toolNames(next.Tools))
	}
	if len(next.Messages) <= len(last.Messages) {
		t.Fatalf("next turn has %d messages, want more than %d", len(next.Messages), len(last.Messages))
	}
	for i := range last.Messages {
		if !reflect.DeepEqual(last.Messages[i], next.Messages[i]) {
			t.Fatalf("message %d differs across the turn boundary:\nturn 1: %+v\nturn 2: %+v", i, last.Messages[i], next.Messages[i])
		}
	}
	// The persisted user message is the one sent, not the bare query.
	if sent := last.Messages[1].Content; !strings.HasPrefix(sent, "[Current time: ") || !strings.Contains(sent, "新建一个 CPU 告警") {
		t.Fatalf("first user message = %q", sent)
	}
}

func toolNames(defs []llm.ToolDefinition) []string {
	out := make([]string, 0, len(defs))
	for _, d := range defs {
		out = append(out, d.Name)
	}
	return out
}

func TestAssembleTurnHistory_PersistsSentUserMessage(t *testing.T) {
	sent := msg("user", "[Current time: 2026-12-05T10:00:00+08:00 (unix 1796436000)]\n\n查 CPU\n\n---\nFront-end context")
	turnMsgs := []aiagent.ChatMessage{
		sent,
		{Role: "assistant", ToolCalls: []llm.ToolCall{{ID: "c1", Name: "query_prometheus"}}},
		{Role: llm.RoleTool, ToolCallID: "c1", ToolName: "query_prometheus", Content: "ok"},
	}

	got := assembleTurnHistory([]aiagent.ChatMessage{msg("user", "q0"), msg("assistant", "a0")}, "查 CPU", turnMsgs, "CPU 正常")

	want := []aiagent.ChatMessage{msg("user", "q0"), msg("assistant", "a0"), sent, turnMsgs[1], turnMsgs[2], msg("assistant", "CPU 正常")}
	assertMsgsEqual(t, got, want)
}
