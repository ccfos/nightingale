package aiagent

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/ccfos/nightingale/v6/aiagent/llm"
	"github.com/ccfos/nightingale/v6/aiagent/prompts"
	"github.com/ccfos/nightingale/v6/models"
)

// TestExecuteNative_CurrentTimeRidesOnUserMessage: the system prompt carries no
// time (it heads every request's cache prefix); the user message opens with
// the current time, and the exact message sent opens the turn's transcript so
// the caller can persist those bytes.
func TestExecuteNative_CurrentTimeRidesOnUserMessage(t *testing.T) {
	fake := &scriptedNativeLLM{rounds: [][]llm.StreamChunk{{{Content: "done"}}}}
	a := &Agent{cfg: &AgentConfig{MaxIterations: 3, Timeout: 30000, UserPromptRendered: "查一下 CPU"}, llmClient: fake}
	streamChan := make(chan *StreamChunk, 100)

	a.executeNative(context.Background(), &AgentRequest{StreamChan: streamChan}, &runCtx{})
	close(streamChan)

	msgs := fake.reqs[0].Messages
	system, user := msgs[0].Content, msgs[len(msgs)-1].Content
	if strings.Contains(system, "Current time") || strings.Contains(system, time.Now().Format("2006-01-02")) {
		t.Fatalf("system prompt must hold no time:\n%s", system)
	}
	if got := withoutTimeNote(t, user); got != "查一下 CPU" {
		t.Fatalf("user message body = %q", got)
	}
	var first []ChatMessage
	for ch := range streamChan {
		if ch.Type == StreamTypeTranscript && first == nil {
			first = ch.Transcript
		}
	}
	if len(first) != 1 || first[0].Role != "user" || first[0].Content != user {
		t.Fatalf("transcript must open with the user message as sent, got %+v", first)
	}
}

func TestBuildNativeSystemPrompt_StaticSectionsInCacheOrder(t *testing.T) {
	dir := t.TempDir()
	writeTestSkill(t, dir, "catalog-skill", "listed in the catalog")
	a := &Agent{
		cfg: &AgentConfig{
			SystemInstructions: "ACTION INSTRUCTIONS",
			GuidedFollowup:     true,
			Skills:             &SkillConfig{},
		},
		skillRegistry: NewSkillRegistry(dir),
	}

	first := a.buildNativeSystemPrompt(&runCtx{})
	time.Sleep(1100 * time.Millisecond) // the old prompt changed every second
	second := a.buildNativeSystemPrompt(&runCtx{})

	if first != second {
		t.Fatalf("system prompt changed between two builds:\n%s\n---\n%s", first, second)
	}
	order := []string{prompts.NativeSystemPrompt[:40], "## Environment", "ACTION INSTRUCTIONS", "catalog-skill", "## Guided Follow-up"}
	last := -1
	for _, part := range order {
		i := strings.Index(first, part)
		if i <= last {
			t.Fatalf("%q at %d, want after %d in:\n%s", part, i, last, first)
		}
		last = i
	}
}

func TestPageActionTool_DefinitionDoesNotDependOnPage(t *testing.T) {
	metric := []models.AssistantPageAction{{Name: "set_metric_query", Description: "Fill PromQL."}}

	raw, err := json.Marshal(buildNativeToolDefs([]AgentTool{pageActionTool()}))
	if err != nil {
		t.Fatal(err)
	}

	// Names of the page's actions live in the system prompt, not in an enum:
	// pages with different actions keep one tool list.
	if strings.Contains(string(raw), "enum") {
		t.Fatalf("page_action definition must not enumerate page actions: %s", raw)
	}
	if !strings.Contains(pageActionSystemPrompt(metric), "set_metric_query: Fill PromQL.") {
		t.Fatal("the system prompt must list the declared actions")
	}
	if _, err := resolvePageActionCall(metric, "c1", `{"name":"set_log_query"}`); err == nil {
		t.Fatal("an action the page did not declare must still be rejected")
	}
}

func TestKeepPageActionLast(t *testing.T) {
	names := func(tools []AgentTool) string {
		var out []string
		for _, tl := range tools {
			out = append(out, tl.Name)
		}
		return strings.Join(out, ",")
	}
	cases := []struct{ in, want string }{
		{"a,page_action,b", "a,b,page_action"},
		{"a,b,page_action", "a,b,page_action"},
		{"a,b", "a,b"},
		{"", ""},
	}
	for _, tc := range cases {
		var tools []AgentTool
		for _, n := range strings.Split(tc.in, ",") {
			if n != "" {
				tools = append(tools, AgentTool{Name: n})
			}
		}
		if got := names(keepPageActionLast(tools)); got != tc.want {
			t.Fatalf("keepPageActionLast(%s) = %s, want %s", tc.in, got, tc.want)
		}
	}
}

// TestRunNativeLoop_SkillToolsInjectedBeforePageAction: a skill loaded mid-turn
// adds its tools ahead of page_action, the order the next turn rebuilds.
func TestRunNativeLoop_SkillToolsInjectedBeforePageAction(t *testing.T) {
	registerRunTestTool(t, "load_skill", func(_ context.Context, _ *ToolDeps, args map[string]interface{}, _ map[string]string) (string, error) {
		return fmt.Sprintf("# Skill: %v\n\nworkflow", args["name"]), nil
	})
	registerFakeBuiltinTools("inj_order_tool")
	dir := t.TempDir()
	writeInjectTestSkill(t, dir, "order-skill", []string{"inj_order_tool"})
	fake := &scriptedNativeLLM{rounds: [][]llm.StreamChunk{
		{{ToolCalls: []llm.ToolCall{{ID: "c1", Name: "load_skill", Arguments: `{"name":"order-skill"}`}}}},
		{{Content: "done"}},
	}}
	a := &Agent{cfg: &AgentConfig{Skills: &SkillConfig{}}, skillRegistry: NewSkillRegistry(dir), llmClient: fake}
	actions := []models.AssistantPageAction{{Name: "set_metric_query"}}
	tools := []AgentTool{{Name: "load_skill", Type: ToolTypeBuiltin}, pageActionTool()}

	a.runNativeLoop(context.Background(), &AgentRequest{PageActions: actions},
		[]ChatMessage{{Role: "user", Content: "分析"}}, buildNativeToolDefs(tools),
		&ToolLoopConfig{MaxIterations: 3, Tools: tools})

	var got []string
	for _, d := range fake.reqs[1].Tools {
		got = append(got, d.Name)
	}
	if strings.Join(got, ",") != "load_skill,inj_order_tool,page_action" {
		t.Fatalf("tools after injection = %v", got)
	}
}

// growTurns returns a history of n turns, each one tool call with an
// observation of obsBytes, as the router persists them.
func growTurns(n, obsBytes int) []ChatMessage {
	var h []ChatMessage
	for i := 0; i < n; i++ {
		id := fmt.Sprintf("c%d", i)
		h = append(h,
			ChatMessage{Role: "user", Content: fmt.Sprintf("question %d", i)},
			ChatMessage{Role: "assistant", ToolCalls: []llm.ToolCall{{ID: id, Name: "query_prometheus", Arguments: `{}`}}},
			ChatMessage{Role: llm.RoleTool, ToolCallID: id, ToolName: "query_prometheus", Content: strings.Repeat("x", obsBytes)},
			ChatMessage{Role: "assistant", Content: fmt.Sprintf("answer %d", i)},
		)
	}
	return h
}

// projectionMoves counts the turns whose projection is not the previous
// turn's projection plus new messages, i.e. the turns that lose the provider's
// cached prefix.
func projectionMoves(turns, obsBytes, budget int) int {
	moves := 0
	var prev []ChatMessage
	for n := 1; n <= turns; n++ {
		cur := projectHistory(growTurns(n, obsBytes), budget)
		if len(cur) < len(prev) || !reflect.DeepEqual(cur[:len(prev)], prev) {
			moves++
		}
		prev = cur
	}
	return moves
}

func TestProjectHistory_ClearingMovesInBatches(t *testing.T) {
	const turns, obsBytes, budget = 60, 2000, 40 * 1024

	moves := projectionMoves(turns, obsBytes, budget)

	// Over budget from about turn 20 on. Clearing just enough rewrites an early
	// observation on 41 of the 60 turns; whole batches move 7 times.
	if moves == 0 || moves > 12 {
		t.Fatalf("projection moved on %d of %d turns, want 1..12", moves, turns)
	}
	got := projectHistory(growTurns(turns, obsBytes), budget)
	cleared := 0
	for _, m := range got {
		if m.Content == clearedObservationNote {
			cleared++
		}
	}
	if cleared == 0 || cleared%HistoryClearBatch != 0 {
		t.Fatalf("cleared %d observations, want a positive multiple of %d", cleared, HistoryClearBatch)
	}
}

func TestProjectHistory_WindowMovesByAnchorTurns(t *testing.T) {
	// Observations of 2 bytes never pay for clearing, so only the window acts.
	const turns, budget = 80, 1200

	moves := projectionMoves(turns, 2, budget)

	// An unanchored window moves on 31 of the 80 turns; anchored, 9 times.
	if moves == 0 || moves > 16 {
		t.Fatalf("window moved on %d of %d turns, want 1..16", moves, turns)
	}
	h := growTurns(turns, 2)
	got := projectHistory(h, budget)
	if !strings.HasPrefix(got[0].Content, "（系统提示：本会话较早的") {
		t.Fatalf("expected a windowed projection, got %+v", got[0])
	}
	_, firstQuestion, _ := strings.Cut(got[0].Content, "\n\n")
	var turn int
	if _, err := fmt.Sscanf(firstQuestion, "question %d", &turn); err != nil || turn%HistoryWindowAnchorTurns != 0 {
		t.Fatalf("window starts at %q, want a turn that is a multiple of %d", firstQuestion, HistoryWindowAnchorTurns)
	}
}
