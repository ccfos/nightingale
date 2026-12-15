package record

import (
	"testing"

	"github.com/ccfos/nightingale/v6/models"
)

func TestLabelsToLabelsProtoSkipsTagWithoutEquals(t *testing.T) {
	rule := &models.RecordingRule{Name: "r", AppendTagsJSON: []string{"env=prod", "team"}}
	labels := labelsToLabelsProto(nil, rule)

	if len(labels) != 2 || labels[1].Name != "env" || labels[1].Value != "prod" {
		t.Fatalf("unexpected labels: %v", labels)
	}
}
