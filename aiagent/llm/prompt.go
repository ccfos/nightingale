package llm

import (
	"fmt"
	"runtime"
	"strings"
	"time"
)

// BuildEnvSection 构建环境信息段落
//
// It holds only values that never change while the process runs. The current
// time used to be here, but the system prompt is the head of every request's
// cache prefix (tools are rendered after it by most OpenAI-compatible chat
// templates), so a per-second timestamp made every new question miss the cache
// for the whole tool list. The time now goes into the user message, see
// CurrentTimeNote.
func BuildEnvSection() string {
	var sb strings.Builder
	sb.WriteString("## Environment\n\n")
	sb.WriteString(fmt.Sprintf("- Platform: %s\n", runtime.GOOS))
	return sb.String()
}

// CurrentTimeNote renders the current time for the head of a user message:
// second precision, zone and Unix seconds, so that tools taking absolute Unix
// timestamps (alert mutes and the like) can be filled in without guessing.
// The note is part of the message the conversation persists, so replaying it
// on later turns keeps the request prefix byte-identical.
func CurrentTimeNote(now time.Time) string {
	return fmt.Sprintf("[Current time: %s (unix %d)]", now.Format(time.RFC3339), now.Unix())
}

// BuildSkillsSection 构建技能指导段落
func BuildSkillsSection(skillContents []string) string {
	if len(skillContents) == 0 {
		return ""
	}

	var sb strings.Builder
	sb.WriteString("## 专项技能指导\n\n")

	if len(skillContents) == 1 {
		sb.WriteString("你已被加载以下专项技能，请参考技能中的流程：\n\n")
		sb.WriteString(skillContents[0])
		sb.WriteString("\n\n")
	} else {
		sb.WriteString("你已被加载以下专项技能，请参考技能中的流程来制定执行计划：\n\n")
		for i, content := range skillContents {
			sb.WriteString(fmt.Sprintf("### 技能 %d\n\n", i+1))
			sb.WriteString(content)
			sb.WriteString("\n\n")
		}
	}

	return sb.String()
}
