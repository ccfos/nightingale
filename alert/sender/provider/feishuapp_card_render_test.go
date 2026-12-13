package provider

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestRenderFeishuCardJSON_ValidJSON(t *testing.T) {
	for name, elements := range map[string][]map[string]any{
		"base card":    nil,
		"with divider": {{"tag": "hr"}},
	} {
		t.Run(name, func(t *testing.T) {
			out, err := renderFeishuCardJSON(&NotifyRequest{}, `Test "Title"`, "## body\nwith \"quotes\"", elements)
			if err != nil {
				t.Fatal(err)
			}
			if !json.Valid([]byte(out)) {
				t.Fatalf("rendered card is not valid JSON:\n%s", out)
			}
			if hasDivider := strings.Contains(out, `"tag":"hr"`); hasDivider != (len(elements) > 0) {
				t.Fatalf("unexpected divider in card: %s", out)
			}
		})
	}
}
