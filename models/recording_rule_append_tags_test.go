package models

import (
	"strings"
	"testing"
)

// Batch field updates skip Verify; UpdateFieldsMap must reject what Verify rejects
// before touching the db.
func TestRecordingRuleUpdateFieldsMapRejectsInvalidAppendTags(t *testing.T) {
	re := &RecordingRule{}
	for _, tc := range []struct {
		value   interface{}
		wantErr string
	}{
		{"team", "AppendTags(team) invalid"},
		// strings.Fields splits on the full-width space, leaving "team" without "="
		{"env=prod\u3000team", "AppendTags(team) invalid"},
		{"1env=prod", "AppendTags(1env=prod) invalid"},
		{float64(1), "append_tags must be a string"},
	} {
		err := re.UpdateFieldsMap(nil, map[string]interface{}{"append_tags": tc.value})
		if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
			t.Fatalf("append_tags %v: expected error containing %q, got: %v", tc.value, tc.wantErr, err)
		}
	}
}
