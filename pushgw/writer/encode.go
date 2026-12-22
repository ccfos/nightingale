package writer

import (
	"encoding/binary"
	"encoding/json"
	"math"
	"math/bits"

	"github.com/prometheus/prometheus/prompb"
)

// appendSeriesProto appends ts as one timeseries field of a WriteRequest. Since a protobuf
// message is the concatenation of its fields, the results of several calls can be joined.
func appendSeriesProto(buf []byte, ts *prompb.TimeSeries) ([]byte, error) {
	if len(ts.Exemplars) > 0 || len(ts.Histograms) > 0 || len(ts.XXX_unrecognized) > 0 {
		data, err := ts.Marshal()
		if err != nil {
			return buf, err
		}
		buf = append(buf, 0x0a)
		buf = binary.AppendUvarint(buf, uint64(len(data)))
		return append(buf, data...), nil
	}

	size := 0
	for i := range ts.Labels {
		n := labelSize(&ts.Labels[i])
		size += 1 + uvarintSize(uint64(n)) + n
	}
	for i := range ts.Samples {
		n := sampleSize(&ts.Samples[i])
		size += 1 + uvarintSize(uint64(n)) + n
	}

	buf = append(buf, 0x0a)
	buf = binary.AppendUvarint(buf, uint64(size))

	for i := range ts.Labels {
		label := &ts.Labels[i]
		buf = append(buf, 0x0a)
		buf = binary.AppendUvarint(buf, uint64(labelSize(label)))
		if len(label.Name) > 0 {
			buf = append(buf, 0x0a)
			buf = binary.AppendUvarint(buf, uint64(len(label.Name)))
			buf = append(buf, label.Name...)
		}
		if len(label.Value) > 0 {
			buf = append(buf, 0x12)
			buf = binary.AppendUvarint(buf, uint64(len(label.Value)))
			buf = append(buf, label.Value...)
		}
	}

	for i := range ts.Samples {
		sample := &ts.Samples[i]
		buf = append(buf, 0x12)
		buf = binary.AppendUvarint(buf, uint64(sampleSize(sample)))
		if sample.Value != 0 {
			buf = append(buf, 0x09)
			buf = binary.LittleEndian.AppendUint64(buf, math.Float64bits(sample.Value))
		}
		if sample.Timestamp != 0 {
			buf = append(buf, 0x10)
			buf = binary.AppendUvarint(buf, uint64(sample.Timestamp))
		}
	}

	return buf, nil
}

func uvarintSize(v uint64) int {
	return (bits.Len64(v|1) + 6) / 7
}

func labelSize(label *prompb.Label) int {
	size := 0
	if n := len(label.Name); n > 0 {
		size += 1 + uvarintSize(uint64(n)) + n
	}
	if n := len(label.Value); n > 0 {
		size += 1 + uvarintSize(uint64(n)) + n
	}
	return size
}

func sampleSize(sample *prompb.Sample) int {
	size := 0
	if sample.Value != 0 {
		size += 1 + 8
	}
	if sample.Timestamp != 0 {
		size += 1 + uvarintSize(uint64(sample.Timestamp))
	}
	return size
}

// appendSeriesJSON appends a comma and ts as an element of a JSON array.
// JSON has no NaN, so these samples are left out.
func appendSeriesJSON(buf []byte, ts *prompb.TimeSeries) ([]byte, error) {
	item := *ts
	for i := range ts.Samples {
		if math.IsNaN(ts.Samples[i].Value) {
			// Other backends share the samples: filter a copy.
			item.Samples = append(make([]prompb.Sample, 0, len(ts.Samples)), ts.Samples...)
			item = filterNaNSamples([]prompb.TimeSeries{item})[0]
			break
		}
	}

	data, err := json.Marshal(item)
	if err != nil {
		return buf, err
	}
	buf = append(buf, ',')
	return append(buf, data...), nil
}
