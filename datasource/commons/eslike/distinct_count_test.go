package eslike

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/olivere/elastic/v7"
	"github.com/prometheus/common/model"
	"github.com/stretchr/testify/require"
)

func TestQueryData_DistinctCountAndCardinality(t *testing.T) {
	for _, fn := range []string{"distinct_count", "cardinality"} {
		t.Run(fn, func(t *testing.T) {
			q := &Query{
				Ref:        "A",
				Index:      "logs-*",
				Start:      120,
				End:        240,
				Interval:   60,
				MetricAggr: MetricAggr{Field: "user_id.keyword", Func: fn},
				GroupBy:    []GroupBy{{Cate: Terms, Field: "service.keyword"}},
			}

			search := func(_ context.Context, _ []string, source interface{}, _, _ int) (*elastic.SearchResult, error) {
				raw, err := json.Marshal(source)
				require.NoError(t, err)
				var body map[string]interface{}
				require.NoError(t, json.Unmarshal(raw, &body))

				ts := body["aggregations"].(map[string]interface{})["ts"].(map[string]interface{})
				svc := ts["aggregations"].(map[string]interface{})["service.keyword"].(map[string]interface{})
				card := svc["aggregations"].(map[string]interface{})["user_id.keyword"].(map[string]interface{})
				cardJSON, err := json.Marshal(card["cardinality"])
				require.NoError(t, err)
				require.JSONEq(t, `{"field":"user_id.keyword"}`, string(cardJSON))

				return &elastic.SearchResult{
					Aggregations: elastic.Aggregations{
						"ts": json.RawMessage(`{"buckets":[
							{"key":120000,"key_as_string":"120000","service.keyword":{"buckets":[{"key":"auth","user_id.keyword":{"value":12}}]}},
							{"key":180000,"key_as_string":"180000","service.keyword":{"buckets":[{"key":"auth","user_id.keyword":{"value":19}}]}}
						]}`),
					},
				}, nil
			}

			items, err := QueryData(context.Background(), q, 1000, "8.0.0", search)

			require.NoError(t, err)
			require.Len(t, items, 1)
			require.Equal(t, model.Metric{
				"__name__":        model.LabelValue("A_user_id.keyword_" + fn),
				"service.keyword": "auth",
			}, items[0].Metric)
			require.Equal(t, [][]float64{{120, 12}, {180, 19}}, items[0].Values)
		})
	}
}
