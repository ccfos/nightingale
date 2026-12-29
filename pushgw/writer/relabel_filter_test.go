package writer

import (
	"math/rand"
	"regexp"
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

func TestRelabel_FilterActionsReturnTheSameLabelsAsRebuilding(t *testing.T) {
	rnd := rand.New(rand.NewSource(1))
	names := []string{"a", "b", "c", "d"}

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
		require.Equal(t, want, got, "labels %v, config %+v", labels, cfg)
	}
}

func TestRelabel_FilterSortsACopy(t *testing.T) {
	labels := []prompb.Label{{Name: "a", Value: "2"}, {Name: "z", Value: "1"}, {Name: "m", Value: "3"}}
	reported := append([]prompb.Label{}, labels...)

	got := relabel(labels, &pconf.RelabelConfig{Action: Keep, SourceLabels: model.LabelNames{"a"}, RegexCompiled: regexp.MustCompile("^2$")})

	require.Equal(t, []prompb.Label{{Name: "z", Value: "1"}, {Name: "m", Value: "3"}, {Name: "a", Value: "2"}}, got)
	require.Equal(t, reported, labels) // the other writers send the same slice
}
