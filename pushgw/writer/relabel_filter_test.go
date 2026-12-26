package writer

import (
	"math/rand"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/ccfos/nightingale/v6/pushgw/pconf"
	"github.com/prometheus/common/model"
	"github.com/prometheus/prometheus/prompb"
	"github.com/stretchr/testify/require"
)

// builderFilter is the straightforward form of the filter actions: it always rebuilds the labels.
func builderFilter(lset []prompb.Label, cfg *pconf.RelabelConfig) []prompb.Label {
	values := make([]string, 0, len(cfg.SourceLabels))
	for _, name := range cfg.SourceLabels {
		values = append(values, getValue(lset, name))
	}
	matched := cfg.RegexCompiled.MatchString(strings.Join(values, cfg.Separator))

	drop := false
	switch cfg.Action {
	case Keep:
		drop = !matched
	case Drop:
		drop = matched
	case DropIfEqual:
		drop = len(values) > 1
		for _, value := range values {
			drop = drop && value == values[0]
		}
	}
	if drop {
		return nil
	}
	return newBuilder(lset).labels()
}

func TestRelabel_FilterActionsKeepTheSameSeriesAsRebuilding(t *testing.T) {
	rnd := rand.New(rand.NewSource(1))
	names := []string{"a", "b", "c", "d"}
	sorted := func(labels []prompb.Label) []prompb.Label {
		out := append([]prompb.Label{}, labels...)
		sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
		return out
	}

	for i := 0; i < 5000; i++ {
		labels := make([]prompb.Label, rnd.Intn(6)) // names repeat in some of them
		for j := range labels {
			labels[j] = prompb.Label{Name: names[rnd.Intn(len(names))], Value: strconv.Itoa(rnd.Intn(3))}
		}
		cfg := &pconf.RelabelConfig{
			Action:        []string{Keep, Drop, DropIfEqual}[rnd.Intn(3)],
			Separator:     ";",
			RegexCompiled: regexp.MustCompile([]string{"^(?:1)$", "^(?:0|2)$", "^(?:1;.*)$", "^(?:)$"}[rnd.Intn(4)]),
		}
		for j := rnd.Intn(4); j > 0; j-- {
			cfg.SourceLabels = append(cfg.SourceLabels, model.LabelName(names[rnd.Intn(len(names))]))
		}

		want := builderFilter(labels, cfg)
		got := relabel(labels, cfg)
		require.Equal(t, sorted(want), sorted(got), "labels %v, config %+v", labels, cfg)
	}
}

func TestRelabel_FilterMergesDuplicatesAmongManyLabels(t *testing.T) {
	var labels []prompb.Label
	for i := 0; i <= maxLabelsToScan; i++ {
		labels = append(labels, prompb.Label{Name: "l" + strconv.Itoa(i), Value: "old"})
	}
	cfg := &pconf.RelabelConfig{Action: Keep, SourceLabels: model.LabelNames{"l1"}, RegexCompiled: regexp.MustCompile("^old$")}
	require.ElementsMatch(t, labels, relabel(labels, cfg))

	got := relabel(append(labels, prompb.Label{Name: "l0", Value: "new"}), cfg)
	require.Len(t, got, len(labels))
	require.Equal(t, "new", getValue(got, "l0"))
}

func TestRelabel_FilterKeepsLabelOrder(t *testing.T) {
	labels := []prompb.Label{{Name: "z", Value: "1"}, {Name: "a", Value: "2"}, {Name: "m", Value: "3"}}
	got := relabel(labels, &pconf.RelabelConfig{Action: Keep, SourceLabels: model.LabelNames{"a"}, RegexCompiled: regexp.MustCompile("^2$")})
	require.Equal(t, labels, got)
}
