package aiagent

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/ccfos/nightingale/v6/aiagent/llm"

	"github.com/toolkits/pkg/logger"
)

// 本文件实现 agent 的唯一执行体：原生 function-calling 工具循环（ReAct 文本
// 协议与无工具的 Direct 模式均已删，不存在其他执行路径）。
// 工具经 tools 参数下发、调用经 tool_calls 解析，结构化 transcript 持久化。
//
// 流式通道约定（与路由层抽卡/A2A 的既有契约严格一致；字段独占路由：
// 思考与正文互斥，绝不双发）：
//   - 推理增量（reasoning_content / reasoning / 思考块）→ StreamTypeThinking（thinking 面板）。
//   - 模型正文增量 → StreamTypeContent 实时流，直接落 content 通道。中间轮的
//     pre-tool-call 评论同样进 content（轮间补段落分隔）。最终答案因此已逐
//     token 下发——executeNativeWithDone 的 Done chunk 据 contentStreamed 打标，
//     路由层只把 Done.Content 当作解析/持久化用的权威正文（= 最终轮正文，
//     不含中间轮评论），不再二次推流，无重复。
//   - 工具调用/结果 emit StreamTypeToolCall / StreamTypeToolResult
//     （Metadata["tool"]）→ 抽卡与 A2A 据此渲染。

// executeNative 工具循环的执行入口（Run 的流式/非流式两条路径都经由此函数）。
func (a *Agent) executeNative(ctx context.Context, req *AgentRequest, rc *runCtx) *AgentResponse {
	userMessage, err := a.buildUserMessage(req)
	if err != nil {
		return &AgentResponse{Error: fmt.Sprintf("failed to build user message: %v", err)}
	}
	// The current time rides on the user message, not the system prompt: the
	// system prompt heads the cache prefix of every request (see BuildEnvSection).
	userMessage = llm.CurrentTimeNote(time.Now()) + "\n\n" + userMessage

	systemPrompt := a.buildNativeSystemPrompt(rc) + pageActionSystemPrompt(req.PageActions)

	// 历史投影：canonical transcript 不变，喂模型的是截断/收窗后的投影
	// （见 context_manager.go）。
	messages := []ChatMessage{{Role: "system", Content: systemPrompt}}
	if len(req.History) > 0 {
		messages = append(messages, projectHistory(req.History, a.cfg.HistoryBudgetBytes)...)
	}
	userTurn := ChatMessage{Role: "user", Content: userMessage}
	messages = append(messages, userTurn)

	requestID := ""
	if req.Metadata != nil {
		requestID = req.Metadata["request_id"]
	}

	logger.Infof("[Agent] native starting: messages=%d, system_len=%d, user_len=%d, history=%d, tools=%d, streaming=%v",
		len(messages), len(systemPrompt), len(userMessage), len(req.History), len(rc.tools), req.StreamChan != nil)

	tools := append([]AgentTool(nil), rc.tools...)
	if len(req.PageActions) > 0 {
		tools = appendToolIfAbsent(tools, pageActionTool())
	}

	config := &ToolLoopConfig{
		MaxIterations:        a.maxIterationsForSkills(rc),
		TimeoutMessage:       "agent execution timeout",
		LogPrefix:            "AI Agent(native)",
		Tools:                tools,
		StreamChan:           req.StreamChan,
		RequestID:            requestID,
		ExtractPartialResult: true,
		EmitTranscript:       true, // 顶层 chat：本轮 transcript 持久化以供下一轮回放
	}
	// The user message opens this turn's transcript, exactly as sent. The
	// caller persists it in place of its own copy of the query, so the next turn
	// replays the same bytes and the provider cache prefix survives the turn
	// boundary.
	emitTranscript(config, userTurn)

	return a.runNativeLoop(ctx, req, messages, buildNativeToolDefs(tools), config)
}

// runNativeLoop 原生 function-calling 循环：调 LLM（带 tools）→ 无 tool_calls
// 即最终答案；有则逐个执行、回灌结构化 tool 结果轮，并 emit 流式事件 +
// 结构化 transcript。
func (a *Agent) runNativeLoop(ctx context.Context, req *AgentRequest, messages []ChatMessage, toolDefs []llm.ToolDefinition, config *ToolLoopConfig) *AgentResponse {
	resp := &AgentResponse{Steps: []ToolStep{}}
	streaming := config.StreamChan != nil
	dedup := newTurnWriteDeduper() // 写类工具幂等：整个循环（跨迭代）内同名同参只执行一次
	callCounts := map[string]int{} // 同名同参调用计数（读类工具重复调用时提醒模型复用结果）
	lang := req.Params["lang"]
	trace := loopTraceID(config.RequestID, req.Params)

	for iteration := 0; iteration < config.MaxIterations; iteration++ {
		select {
		case <-ctx.Done():
			resp.Error = config.TimeoutMessage
			resp.Iterations = iteration
			return resp
		default:
		}

		out, err := a.callLLMNative(ctx, messages, toolDefs, config.StreamChan, config.RequestID, lang)
		content, calls := out.Content, out.ToolCalls
		if err != nil {
			resp.Error = fmt.Sprintf("LLM call failed at iteration %d: %v", iteration, err)
			resp.Iterations = iteration
			return resp
		}

		logLLMRound(config, trace, iteration, out)

		// 无工具调用 = 最终答案（原生协议的天然完成信号）。
		if len(calls) == 0 {
			resp.Content = content
			resp.contentStreamed = streaming // 正文已逐 token 走 StreamTypeContent，Done 不再推流
			resp.Iterations = iteration + 1
			resp.Success = true
			return resp
		}

		// 中间轮评论（与 tool_calls 同轮的正文）已实时进 content 通道；补一个
		// 段落分隔，避免与后续轮正文/最终答案在 markdown 里粘连成一段。
		if streaming && strings.TrimSpace(content) != "" {
			config.StreamChan <- &StreamChunk{
				Type:      StreamTypeContent,
				Delta:     "\n\n",
				RequestID: config.RequestID,
				Timestamp: time.Now().UnixMilli(),
			}
		}

		// Gemini 等不回 call id 的端点：合成确定性 id，保证 transcript 回放时
		// tool_call_id 配对完整（OpenAI/Claude 回放都要求成对）。
		for i := range calls {
			if calls[i].ID == "" {
				calls[i].ID = fmt.Sprintf("call_%d_%d", iteration, i)
			}
		}

		// ThinkingBlocks 随 assistant 轮进入上下文与 transcript：Anthropic 系开启
		// thinking 后，续轮回填这些块（带签名）是 API 硬性要求。ReasoningContent
		// （OpenAI 兼容端点）只进本回合上下文，不随 transcript 持久化。
		asstTurn := ChatMessage{Role: "assistant", Content: content, ToolCalls: calls, ThinkingBlocks: out.ThinkingBlocks, ReasoningContent: out.Reasoning, ReasoningField: out.ReasoningField}
		messages = append(messages, asstTurn)
		turn := []ChatMessage{asstTurn}

		for _, tc := range calls {
			step := ToolStep{Thought: content, Action: tc.Name, ActionInput: tc.Arguments}

			// page_action belongs to the browser. Unlike server-side tools it has
			// no tool-progress card; the router renders its terminal response as a
			// page_action block instead.
			if streaming && tc.Name != pageActionToolName {
				config.StreamChan <- &StreamChunk{
					Type:      StreamTypeToolCall,
					Content:   tc.Name,
					Metadata:  map[string]interface{}{"input": tc.Arguments},
					RequestID: config.RequestID,
					Timestamp: time.Now().UnixMilli(),
				}
			}

			callKey := tc.Name + "\x00" + tc.Arguments
			callCounts[callKey]++
			toolStart := time.Now()

			// page_action is the only tool whose execution belongs to the
			// browser. Validate the chosen action and arguments. On success, emit
			// a terminal command and deliberately omit it from the transcript so a
			// later turn cannot replay a stale page operation. A failed call stays
			// in the transcript as normal tool error evidence for the next retry.
			if tc.Name == pageActionToolName {
				call, err := resolvePageActionCall(req.PageActions, tc.ID, tc.Arguments)
				if err != nil {
					observation := "Error: " + err.Error()
					messages = append(messages, ChatMessage{Role: llm.RoleTool, ToolCallID: tc.ID, ToolName: tc.Name, Content: observation})
					turn = append(turn, ChatMessage{Role: llm.RoleTool, ToolCallID: tc.ID, ToolName: tc.Name, Content: observation})
					// This browser-owned call has no matching tool-progress frame.
					// Keep its error in the model transcript for a retry, but do not
					// publish an orphan tool-result frame to stream consumers.
					continue
				}
				// Preserve only completed tool calls before the terminal page action.
				// The page action itself stays out of the replayable transcript.
				if len(turn) > 1 {
					completed := turn[1:]
					asst := turn[0]
					asst.ToolCalls = asst.ToolCalls[:len(completed)]
					emitTranscript(config, append([]ChatMessage{asst}, completed...)...)
				}
				emitPageAction(config, call)
				resp.Content = ""
				resp.Iterations = iteration + 1
				resp.Success = true
				return resp
			}

			var observation string
			if cached, hit := dedup.lookup(tc.Name, tc.Arguments); hit {
				// 同轮同名同参的写工具重复调用：复用首次结果，不重复落库。
				observation = cached + "\n\n(本轮已用相同参数执行过该写操作，以上为首次执行结果，未重复执行)"
			} else {
				var interrupt *ToolInterrupt
				observation, interrupt = a.executeToolI(ctx, tc.Name, tc.Arguments, req, config.Tools)
				if interrupt != nil {
					// 人在环中断：确认文案即本轮答复；被中断的调用不产 ToolResult/
					// transcript（重放所需状态在 Pending 里，无需进入对话历史）。
					// 同轮先行工具可能已执行（写操作已落库）：把已完成的调用配对
					// 持久化，否则下一轮模型对已发生的副作用失忆、可能重复执行。
					// assistant 轮的 ToolCalls 必须裁剪到只保留有结果的调用——带上
					// 被中断/未执行的调用会形成孤儿 tool_use，回放链路没有配对修复
					// （assembleTurnHistory 纯拼接），provider 会整单拒绝。
					if len(turn) > 1 {
						executed := turn[1:]
						asst := turn[0]
						asst.ToolCalls = asst.ToolCalls[:len(executed)] // 按序执行，前 N 个即已完成的
						emitTranscript(config, append([]ChatMessage{asst}, executed...)...)
					}
					emitInterrupt(config, interrupt, tc.Name)
					resp.Content = interrupt.Prompt
					resp.Iterations = iteration + 1
					resp.Success = true
					return resp
				}
				dedup.record(tc.Name, tc.Arguments, observation)
			}
			logToolCall(config, trace, iteration, tc, observation, callCounts[callKey], time.Since(toolStart))

			// 工具渐进披露：load_skill 成功后把该
			// 技能声明的 builtin_tools 注入工具表并重建 toolDefs，下一迭代原生
			// tools 参数即包含它们；观测尾部附注新工具名，模型当轮即知。
			if tc.Name == "load_skill" && !strings.HasPrefix(observation, "Error:") {
				if name := skillNameFromLoadArgs(tc.Arguments); name != "" {
					var added []string
					config.Tools, added = a.injectSkillTools(config.Tools, name)
					if len(added) > 0 {
						// Same order as the next turn rebuilds it (page_action
						// last), so the tool list does not change again there.
						config.Tools = keepPageActionLast(config.Tools)
						toolDefs = buildNativeToolDefs(config.Tools)
						observation += "\n\n(已随技能启用工具: " + strings.Join(added, ", ") + ")"
					}
				}
			}
			step.Observation = observation
			resp.Steps = append(resp.Steps, step)

			if streaming {
				config.StreamChan <- &StreamChunk{
					Type:      StreamTypeToolResult,
					Content:   observation,
					Metadata:  map[string]interface{}{"tool": tc.Name},
					RequestID: config.RequestID,
					Timestamp: time.Now().UnixMilli(),
				}
			}

			toolTurn := ChatMessage{Role: llm.RoleTool, ToolCallID: tc.ID, ToolName: tc.Name, Content: observation}
			// messages 收的是投影副本：本轮观测在这里就按 LiveObservationCapBytes
			// 收口，否则一次超大工具结果会原样留在 messages 里，被剩余每次迭代
			// 重复送进请求（跨轮的 projectHistory 此时还够不着它）。turn 进
			// canonical transcript，永远收原文。
			messages = append(messages, capObservation(toolTurn, LiveObservationCapBytes))
			// 读类工具同名同参重复调用：只在喂模型的投影里提示复用结果，不进
			// steps/ToolResult/transcript（下一轮回放时"本轮"已不成立）。
			appendToLastMessage(messages, repeatedCallNote(tc.Name, callCounts[callKey], lang))
			turn = append(turn, toolTurn)
		}

		// 结构化 transcript：assistant(tool_calls) + tool 结果轮成组持久化，
		// 工具产物（如 proposal_id）下一轮直接以原生形态回放。
		emitTranscript(config, turn...)

		// 预算将尽：只在喂模型的 messages 里提醒收敛，transcript 不带。
		appendToLastMessage(messages, budgetWarningNote(iteration, config.MaxIterations, lang))
	}

	resp.Error = fmt.Sprintf("reached maximum iterations (%d)", config.MaxIterations)
	resp.Iterations = config.MaxIterations
	resp.Incomplete = true
	logger.Warningf("%s reached max iterations: trace=%s max=%d tool_calls=%d", config.LogPrefix, trace, config.MaxIterations, len(resp.Steps))
	if config.ExtractPartialResult && len(resp.Steps) > 0 {
		a.finalizeExhaustedLoop(ctx, req, messages, toolDefs, config, resp)
	}
	return resp
}

// nativeLLMResult 是单次原生 LLM 调用聚合后的结果。
type nativeLLMResult struct {
	Content        string
	ToolCalls      []llm.ToolCall
	ThinkingBlocks []llm.ThinkingBlock // Anthropic 系：带签名，续轮回填
	Reasoning      string              // OpenAI 兼容端点的推理文本，本回合工具续轮回填
	ReasoningField string              // 推理所用字段名，回填时沿用
	FinishReason   string
	Usage          *llm.Usage // nil when the provider reported none
}

// callLLMNative 以原生 tools 参数调用 LLM 并聚合单次调用的结果（正文、
// 工具调用、思考块、推理文本）。
//
// 流式时按字段独占路由（杜绝"思考面板 ≡ 回答"的双发）：推理增量走
// StreamTypeThinking，正文增量走 StreamTypeContent，互斥。
// 工具调用由各 provider 在流内聚合完整后整块抛出（OpenAI 按 index 归槽、
// Claude 在 content_block_stop 收尾），这里直接累积即可；
// Anthropic 系的完整思考块（含签名）在块收尾时整块到达，累积后随 assistant 轮回填。
func (a *Agent) callLLMNative(ctx context.Context, messages []ChatMessage, toolDefs []llm.ToolDefinition, streamChan chan *StreamChunk, requestID, lang string) (nativeLLMResult, error) {
	if err := a.checkLLMClient(); err != nil {
		return nativeLLMResult{}, err
	}

	llmReq := buildLLMRequest(messages)
	llmReq.Tools = toolDefs

	if streamChan == nil {
		genResp, err := a.llmClient.Generate(ctx, llmReq)
		if err != nil {
			return nativeLLMResult{}, err
		}
		content, err := applyFinishReason(genResp.Content, genResp.ToolCalls, genResp.FinishReason, lang, nil)
		return nativeLLMResult{
			Content:        content,
			ToolCalls:      genResp.ToolCalls,
			ThinkingBlocks: genResp.ThinkingBlocks,
			Reasoning:      genResp.ReasoningContent,
			ReasoningField: genResp.ReasoningField,
			FinishReason:   genResp.FinishReason,
			Usage:          genResp.Usage,
		}, err
	}

	stream, err := a.llmClient.GenerateStream(ctx, llmReq)
	if err != nil {
		logger.Errorf("[Agent] GenerateStream(native) failed provider=%s: %v", a.llmClient.Name(), err)
		return nativeLLMResult{}, fmt.Errorf("LLM stream error: %w", err)
	}

	var content, reasoning strings.Builder
	var out nativeLLMResult
	emit := func(chunkType, delta string) {
		streamChan <- &StreamChunk{
			Type:      chunkType,
			Delta:     delta,
			RequestID: requestID,
			Timestamp: time.Now().UnixMilli(),
		}
	}

	for chunk := range stream {
		if chunk.Error != nil {
			go drainStream(stream)
			out.Content, out.Reasoning = content.String(), reasoning.String()
			return out, fmt.Errorf("stream error: %w", chunk.Error)
		}
		if chunk.Reasoning != "" {
			reasoning.WriteString(chunk.Reasoning)
			if out.ReasoningField == "" {
				out.ReasoningField = chunk.ReasoningField
			}
			emit(StreamTypeThinking, chunk.Reasoning)
		}
		if chunk.ThinkingBlock != nil {
			out.ThinkingBlocks = append(out.ThinkingBlocks, *chunk.ThinkingBlock)
		}
		if chunk.Content != "" {
			content.WriteString(chunk.Content)
			emit(StreamTypeContent, chunk.Content)
		}
		if chunk.FinishReason != "" {
			out.FinishReason = chunk.FinishReason
		}
		if chunk.Usage != nil {
			out.Usage = chunk.Usage
		}
		out.ToolCalls = append(out.ToolCalls, chunk.ToolCalls...)
		if chunk.Done {
			break
		}
	}

	out.Reasoning = reasoning.String()
	out.Content, err = applyFinishReason(content.String(), out.ToolCalls, out.FinishReason, lang,
		func(note string) { emit(StreamTypeContent, note) })
	return out, err
}

// applyFinishReason 把 provider 上报的异常结束原因转成显式信号：拦截类
// （SAFETY/content_filter/refusal）判错——正文不可信，不能伪装成完整回答；
// 截断类（max_tokens/length）在正文尾部追加可见提示，半截答案仍有价值。
// 有 tool_calls 时不干预：截断的调用参数本就靠工具执行报错喂回模型重试
// （见 openai.go finish 的注释），整轮报错反而打断该机制。
// lang 取 req.Params["lang"]（router 注入的 UI 语言），截断提示按其选取 zh/en。
func applyFinishReason(content string, calls []llm.ToolCall, reason, lang string, emitNote func(string)) (string, error) {
	if len(calls) > 0 {
		return content, nil
	}
	switch llm.ClassifyFinish(reason) {
	case llm.FinishBlocked:
		return content, fmt.Errorf("LLM output blocked by provider (finish_reason=%s)", reason)
	case llm.FinishTruncated:
		note := LangText(lang,
			"\n\n（输出达到长度上限，回答被截断）",
			"\n\n(The output hit the length limit and the answer was truncated.)")
		if emitNote != nil {
			emitNote(note)
		}
		return content + note, nil
	}
	return content, nil
}

// buildNativeToolDefs 把 AgentTool 的扁平参数表编译成 JSON-Schema 形态的
// llm.ToolDefinition，供原生 tools 参数下发。
func buildNativeToolDefs(tools []AgentTool) []llm.ToolDefinition {
	defs := make([]llm.ToolDefinition, 0, len(tools))
	for _, t := range tools {
		if t.InputSchema != nil {
			defs = append(defs, llm.ToolDefinition{Name: t.Name, Description: t.Description, Parameters: t.InputSchema})
			continue
		}
		props := map[string]interface{}{}
		var required []string
		for _, p := range t.Parameters {
			props[p.Name] = map[string]interface{}{
				"type":        normalizeJSONSchemaType(p.Type),
				"description": p.Description,
			}
			if p.Required {
				required = append(required, p.Name)
			}
		}
		params := map[string]interface{}{"type": "object", "properties": props}
		if len(required) > 0 {
			params["required"] = required
		}
		defs = append(defs, llm.ToolDefinition{
			Name:        t.Name,
			Description: t.Description,
			Parameters:  params,
		})
	}
	return defs
}

// normalizeJSONSchemaType 把工具定义里随手写的类型名归一到 JSON-Schema 类型，
// 未知类型按 string 兜底（provider 对非法类型会整单拒绝，宁可宽松）。
func normalizeJSONSchemaType(t string) string {
	switch strings.ToLower(strings.TrimSpace(t)) {
	case "int", "integer", "int64":
		return "integer"
	case "bool", "boolean":
		return "boolean"
	case "float", "double", "number":
		return "number"
	case "object", "map":
		return "object"
	case "array", "list":
		return "array"
	default:
		return "string"
	}
}

// maxIterationsForSkills 取全局默认与所有激活 skill 声明的 MaxIterations 的最大值
// （skill 可在 frontmatter 为多步工作流抬高上限）。
func (a *Agent) maxIterationsForSkills(rc *runCtx) int {
	maxIter := a.cfg.MaxIterations
	for _, sk := range rc.skills {
		if sk == nil || sk.Metadata == nil {
			continue
		}
		if sk.Metadata.MaxIterations > maxIter {
			maxIter = sk.Metadata.MaxIterations
			logger.Infof("[Agent] skill %q raised MaxIterations to %d", sk.Metadata.Name, maxIter)
		}
	}
	return maxIter
}

// emitInterrupt 把工具的人在环中断交给路由层（持久化 Pending 并结束本轮）。
func emitInterrupt(config *ToolLoopConfig, ti *ToolInterrupt, toolName string) {
	if config.StreamChan == nil {
		return
	}
	config.StreamChan <- &StreamChunk{
		Type:    StreamTypeInterrupt,
		Content: ti.Prompt,
		Metadata: map[string]interface{}{
			"kind":        ti.Kind,
			"tool":        toolName,
			"resume_args": ti.ResumeArgs,
			// form 仅 input 类非空：form_select 载荷，路由层渲染成与 preflight
			// 同契约的表单 response。
			"form": ti.Form,
			// 仅 approval 类：确认并重放成功后，是否把工具结果回接 agent 续跑。
			"resume_after_confirm": ti.ResumeAfterConfirm,
		},
		RequestID: config.RequestID,
		Timestamp: time.Now().UnixMilli(),
	}
}

// emitTranscript 在流式且开启 EmitTranscript 时，把本轮新追加的规范消息经 StreamChan
// 交给路由层持久化。非流式或关闭时为 no-op。
func emitTranscript(config *ToolLoopConfig, msgs ...ChatMessage) {
	if config.StreamChan == nil || !config.EmitTranscript || len(msgs) == 0 {
		return
	}
	config.StreamChan <- &StreamChunk{
		Type:       StreamTypeTranscript,
		Transcript: msgs,
		RequestID:  config.RequestID,
		Timestamp:  time.Now().UnixMilli(),
	}
}

// executeNativeWithDone 执行工具循环并在流式模式下发送 done/error chunk
// 用于流式模式的顶层调用
func (a *Agent) executeNativeWithDone(ctx context.Context, req *AgentRequest, rc *runCtx) {
	streamChan := req.StreamChan
	requestID := ""
	if req.Metadata != nil {
		requestID = req.Metadata["request_id"]
	}

	resp := a.executeNative(ctx, req, rc)

	// 纯失败（LLM 错误/超时，无任何可展示产出）才走 Error chunk。带部分产出的
	// max-iteration 截断（finalizeExhaustedLoop 的收尾总结/进度摘要）落到下面的
	// Done 分支并打 incomplete 标：用户能看到已有分析而非一句超时错误，路由层
	// 据标记把消息记为未完成，不与正常完成的回答混淆。
	if resp.Error != "" && !resp.Success && resp.Content == "" {
		streamChan <- &StreamChunk{
			Type:      StreamTypeError,
			Error:     resp.Error,
			Done:      true,
			RequestID: requestID,
			Timestamp: time.Now().UnixMilli(),
		}
		return
	}

	done := &StreamChunk{
		Type:      StreamTypeDone,
		Content:   resp.Content,
		Done:      true,
		RequestID: requestID,
		Timestamp: time.Now().UnixMilli(),
	}
	if resp.contentStreamed {
		// 流式路径：正文已逐 token 走 StreamTypeContent 下发。打标让路由层
		// 把 Done.Content 仅当作解析/持久化用的权威正文（= 最终轮正文，不含中间轮
		// 评论），不再二次推流——否则回答整段重复。
		done.Metadata = map[string]interface{}{"content_streamed": true}
	}
	if resp.Incomplete {
		if done.Metadata == nil {
			done.Metadata = map[string]interface{}{}
		}
		done.Metadata["incomplete"] = true
	}
	streamChan <- done
}
