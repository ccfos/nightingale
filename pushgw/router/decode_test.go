package router

import (
	"bytes"
	"math"
	"runtime"
	"testing"

	"github.com/gogo/protobuf/proto"
	"github.com/golang/snappy"
	"github.com/prometheus/prometheus/prompb"
	"github.com/stretchr/testify/require"
)

func marshalRequest(t testing.TB, req *prompb.WriteRequest) []byte {
	t.Helper()
	data, err := proto.Marshal(req)
	require.NoError(t, err)
	return data
}

func plainRequest() *prompb.WriteRequest {
	return &prompb.WriteRequest{Timeseries: []prompb.TimeSeries{
		{
			Labels:  []prompb.Label{{Name: "__name__", Value: "cpu"}, {Name: "ident", Value: "主机"}, {Name: "empty"}},
			Samples: []prompb.Sample{{Value: 1.5, Timestamp: 1700000000123}, {Value: -2, Timestamp: -5}},
		},
		{Samples: []prompb.Sample{{Value: math.Inf(1)}}},
		{Labels: []prompb.Label{{Name: "__name__", Value: "no_samples"}}},
		{},
	}}
}

func TestDecodeSeries_MatchesGeneratedCode(t *testing.T) {
	withMetadata := plainRequest()
	withMetadata.Metadata = []prompb.MetricMetadata{{MetricFamilyName: "cpu", Help: "help"}}
	withExemplar := plainRequest()
	withExemplar.Timeseries[0].Exemplars = []prompb.Exemplar{{Labels: []prompb.Label{{Name: "trace_id", Value: "1"}}, Value: 1}}
	withHistogram := plainRequest()
	withHistogram.Timeseries[0].Histograms = []prompb.Histogram{{Sum: 3, Timestamp: 4}}

	cases := []struct {
		name string
		req  *prompb.WriteRequest
		fast bool
	}{
		{"labels and samples", plainRequest(), true},
		{"metadata is skipped", withMetadata, true},
		{"empty request", &prompb.WriteRequest{}, true},
		{"exemplars", withExemplar, false},
		{"histograms", withHistogram, false},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			raw := marshalRequest(t, tt.req)
			_, ok := parseSeries(raw)
			require.Equal(t, tt.fast, ok)

			body := snappy.Encode(nil, raw)
			want, err := DecodeWriteRequest(bytes.NewReader(body))
			require.NoError(t, err)
			got, err := decodeSeries(bytes.NewReader(body))
			require.NoError(t, err)
			require.Equal(t, len(want.Timeseries), len(got))
			for i := range got {
				require.Equal(t, want.Timeseries[i], got[i])
			}
		})
	}
}

func TestDecodeSeries_RejectsMalformedInput(t *testing.T) {
	_, err := decodeSeries(bytes.NewReader([]byte("not snappy")))
	require.Error(t, err)

	raw := marshalRequest(t, plainRequest())
	_, err = decodeSeries(bytes.NewReader(snappy.Encode(nil, raw[:len(raw)-20])))
	require.Error(t, err)
}

func TestDecodeSeries_AppendingLabelsDoesNotTouchOtherSeries(t *testing.T) {
	req := &prompb.WriteRequest{}
	for _, name := range []string{"a", "b", "c"} {
		req.Timeseries = append(req.Timeseries, prompb.TimeSeries{Labels: []prompb.Label{{Name: "__name__", Value: name}}})
	}
	series, ok := parseSeries(marshalRequest(t, req))
	require.True(t, ok)

	for i := range series {
		for j := 0; j < 2*spareLabels; j++ {
			series[i].Labels = append(series[i].Labels, prompb.Label{Name: "tag", Value: "x"})
		}
	}
	for i, name := range []string{"a", "b", "c"} {
		require.Equal(t, prompb.Label{Name: "__name__", Value: name}, series[i].Labels[0])
		require.Len(t, series[i].Labels, 1+2*spareLabels)
	}
}

// A HandleTS hook may keep a series after the request, e.g. to queue it elsewhere.
func TestDecodeSeries_SeriesStayValidAfterOtherRequests(t *testing.T) {
	body := snappy.Encode(nil, marshalRequest(t, plainRequest()))
	kept, err := decodeSeries(bytes.NewReader(body))
	require.NoError(t, err)

	other := plainRequest()
	for i := range other.Timeseries[0].Labels {
		other.Timeseries[0].Labels[i] = prompb.Label{Name: "overwritten", Value: "overwritten"}
	}
	otherBody := snappy.Encode(nil, marshalRequest(t, other))
	for i := 0; i < 100; i++ {
		_, err := decodeSeries(bytes.NewReader(otherBody))
		require.NoError(t, err)
	}
	runtime.GC()

	require.Equal(t, plainRequest().Timeseries[0], kept[0])
}

func FuzzParseSeries(f *testing.F) {
	raw := marshalRequest(f, plainRequest())
	f.Add(raw)
	f.Add(raw[:len(raw)/2])
	f.Add([]byte{0x0a, 0x04, 0x0a, 0x02, 0x12, 0x00})       // value before (missing) name
	f.Add([]byte{0x0a, 0x04, 0x12, 0x02, 0x18, 0x01})       // unknown sample field
	f.Add([]byte{0x0a, 0x04, 0x12, 0x02, 0x10, 0x80})       // truncated varint
	f.Add([]byte{0x0a, 0xff, 0xff, 0xff, 0xff, 0x0f, 0x00}) // length beyond the input

	f.Fuzz(func(t *testing.T, data []byte) {
		got, ok := parseSeries(data)
		if !ok {
			return
		}
		var want prompb.WriteRequest
		if err := proto.Unmarshal(data, &want); err != nil {
			// Metadata is skipped without looking inside, the generated code may refuse it.
			if bytes.Contains(data, []byte{keyRequestMetadata}) {
				return
			}
			t.Fatalf("accepted input that the generated code refuses: %v", err)
		}
		require.Equal(t, len(want.Timeseries), len(got))
		for i := range got {
			require.Equal(t, want.Timeseries[i].String(), got[i].String()) // NaN != NaN
		}
	})
}
