package router

import (
	"testing"

	"github.com/ccfos/nightingale/v6/memsto"
	"github.com/ccfos/nightingale/v6/models"
	"github.com/ccfos/nightingale/v6/pushgw/pconf"
	"github.com/prometheus/prometheus/prompb"
	"github.com/stretchr/testify/require"
)

func TestAppendLabels_AppendsInFixedOrder(t *testing.T) {
	rt := &Router{Pushgw: pconf.Pushgw{BusiGroupLabelKey: "busigroup"}}
	target := &models.Target{TagsMap: map[string]string{"zone": "z", "app": "a", "idc": "i", "env": "e"}}

	for i := 0; i < 50; i++ { // map iteration order is random
		pt := &prompb.TimeSeries{Labels: []prompb.Label{{Name: "ident", Value: "host"}}}
		rt.AppendLabels(pt, target, nil)
		require.Equal(t, []prompb.Label{
			{Name: "ident", Value: "host"}, {Name: "app", Value: "a"}, {Name: "env", Value: "e"},
			{Name: "idc", Value: "i"}, {Name: "zone", Value: "z"},
		}, pt.Labels)
	}
}

func TestAppendLabels_BusiGroupTagIsNotDuplicated(t *testing.T) {
	rt := &Router{Pushgw: pconf.Pushgw{BusiGroupLabelKey: "busigroup"}}
	groups := &memsto.BusiGroupCacheType{}
	groups.Set(map[int64]*models.BusiGroup{7: {Id: 7, LabelEnable: 1, LabelValue: "group"}}, 1, 1)
	pt := &prompb.TimeSeries{Labels: []prompb.Label{{Name: "ident", Value: "host"}}}

	rt.AppendLabels(pt, &models.Target{GroupId: 7, TagsMap: map[string]string{"busigroup": "tag"}}, groups)

	require.Equal(t, []prompb.Label{{Name: "ident", Value: "host"}, {Name: "busigroup", Value: "group"}}, pt.Labels)
}

func TestDuplicateLabels_TheLastOneCounts(t *testing.T) {
	rt := &Router{Pushgw: pconf.Pushgw{LabelRewrite: true, BusiGroupLabelKey: "busigroup", DropSample: []map[string]string{{"env": "b"}}}}
	rt.initDropSampleFilters()

	item := DatadogMetric{Metric: "m", Host: "host", Tags: []string{"env:a", "env:b"}}
	pt, _, err := item.ToProm()
	require.NoError(t, err)
	require.True(t, rt.DropSample(pt))

	rt.AppendLabels(pt, &models.Target{TagsMap: map[string]string{"env": "target"}}, nil)
	require.Equal(t, []prompb.Label{
		{Name: "__name__", Value: "m"}, {Name: "env", Value: "a"}, {Name: "env", Value: "target"}, {Name: "ident", Value: "host"},
	}, pt.Labels)
}
