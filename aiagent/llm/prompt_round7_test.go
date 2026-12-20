package llm

import (
	"fmt"
	"runtime"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestBuildSkillsSection_FormatsLoadedSkills(t *testing.T) {
	cases := []struct {
		name   string
		skills []string
		want   string
	}{
		{name: "none", want: ""},
		{
			name:   "single skill",
			skills: []string{"Inspect CPU."},
			want:   "## 专项技能指导\n\n你已被加载以下专项技能，请参考技能中的流程：\n\nInspect CPU.\n\n",
		},
		{
			name:   "ordered skills",
			skills: []string{"Inspect CPU.", "Inspect memory."},
			want: "## 专项技能指导\n\n你已被加载以下专项技能，请参考技能中的流程来制定执行计划：\n\n" +
				"### 技能 1\n\nInspect CPU.\n\n### 技能 2\n\nInspect memory.\n\n",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := BuildSkillsSection(tc.skills)

			require.Equal(t, tc.want, got)
		})
	}
}

func TestBuildEnvSection_HoldsNoTime(t *testing.T) {
	got := BuildEnvSection()

	// The system prompt heads every request's cache prefix: nothing in it may
	// change from one request to the next.
	require.Equal(t, "## Environment\n\n- Platform: "+runtime.GOOS+"\n", got)
}

func TestCurrentTimeNote_ProvidesConsistentTimeAndUnixSeconds(t *testing.T) {
	instant := time.Date(2026, 12, 5, 9, 30, 15, 0, time.FixedZone("CST", 8*3600))

	got := CurrentTimeNote(instant)

	require.Equal(t, fmt.Sprintf("[Current time: 2026-12-05T09:30:15+08:00 (unix %d)]", instant.Unix()), got)
}

func TestBuildToolDefinition_OnlyIncludesNonemptyRequiredFields(t *testing.T) {
	cases := []struct {
		name     string
		required []string
	}{
		{name: "optional"},
		{name: "required host", required: []string{"host"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			properties := map[string]interface{}{"host": map[string]interface{}{"type": "string"}}

			got := BuildToolDefinition("lookup", "Find a host", properties, tc.required)

			require.Equal(t, "lookup", got.Name)
			require.Equal(t, "Find a host", got.Description)
			want := map[string]interface{}{"type": "object", "properties": properties}
			if len(tc.required) > 0 {
				want["required"] = tc.required
			}
			require.Equal(t, want, got.Parameters)
		})
	}
}
