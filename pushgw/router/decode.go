package router

import (
	"bytes"
	"encoding/binary"
	"io"
	"math"
	"unsafe"

	"github.com/gogo/protobuf/proto"
	"github.com/golang/snappy"
	"github.com/prometheus/prometheus/prompb"
)

// spareLabels is the room left behind the labels of every series, so that appending
// target tags does not have to reallocate them.
const spareLabels = 8

// Field keys of the remote write messages: field number << 3 | wire type.
const (
	keyRequestTimeseries = 1<<3 | 2
	keyRequestMetadata   = 3<<3 | 2
	keySeriesLabel       = 1<<3 | 2
	keySeriesSample      = 2<<3 | 2
	keyLabelName         = 1<<3 | 2
	keyLabelValue        = 2<<3 | 2
	keySampleValue       = 1<<3 | 1
	keySampleTimestamp   = 2<<3 | 0
)

// decodeSeries reads a snappy compressed remote write request.
//
// Label strings point into the decompressed buffer instead of being copied one by one.
// That buffer and the slices behind the series are allocated per request and never reused,
// so a series stays valid for as long as something refers to it. Keeping a single string
// keeps the whole buffer in memory though: clone what outlives the request.
func decodeSeries(r io.Reader) ([]prompb.TimeSeries, error) {
	bodyBufP := decodeBodyBufPool.Get().(*[]byte)
	defer func() {
		if cap(*bodyBufP) <= maxPooledBufCap {
			decodeBodyBufPool.Put(bodyBufP)
		}
	}()

	buf := bytes.NewBuffer((*bodyBufP)[:0])
	if _, err := io.Copy(buf, r); err != nil {
		return nil, err
	}
	*bodyBufP = buf.Bytes()

	raw, err := snappy.Decode(nil, buf.Bytes())
	if err != nil {
		return nil, err
	}

	if series, ok := parseSeries(raw); ok {
		return series, nil
	}

	// Exemplars, histograms, unknown fields and malformed input are left to the generated code.
	req := &prompb.WriteRequest{}
	if err := proto.Unmarshal(raw, req); err != nil {
		return nil, err
	}
	return req.Timeseries, nil
}

// parseSeries returns false if the message has anything but plain labels and samples.
func parseSeries(raw []byte) ([]prompb.TimeSeries, bool) {
	var seriesCount, labelCount, sampleCount int
	for data := raw; len(data) > 0; {
		key, msg, rest, ok := nextBytes(data)
		if !ok {
			return nil, false
		}
		data = rest

		if key == keyRequestMetadata {
			continue
		}
		if key != keyRequestTimeseries {
			return nil, false
		}

		seriesCount++
		for len(msg) > 0 {
			key, _, rest, ok := nextBytes(msg)
			if !ok {
				return nil, false
			}
			msg = rest

			switch key {
			case keySeriesLabel:
				labelCount++
			case keySeriesSample:
				sampleCount++
			default:
				return nil, false
			}
		}
	}

	series := make([]prompb.TimeSeries, 0, seriesCount)
	labels := make([]prompb.Label, labelCount+seriesCount*spareLabels)
	samples := make([]prompb.Sample, sampleCount)

	for data := raw; len(data) > 0; {
		key, msg, rest, _ := nextBytes(data)
		data = rest
		if key == keyRequestMetadata {
			continue
		}

		var labelN, sampleN int
		for len(msg) > 0 {
			key, field, rest, _ := nextBytes(msg)
			msg = rest

			if key == keySeriesLabel {
				if !parseLabel(field, &labels[labelN]) {
					return nil, false
				}
				labelN++
			} else {
				if !parseSample(field, &samples[sampleN]) {
					return nil, false
				}
				sampleN++
			}
		}

		var ts prompb.TimeSeries
		if labelN > 0 {
			ts.Labels = labels[: labelN : labelN+spareLabels]
		}
		if sampleN > 0 {
			ts.Samples = samples[:sampleN:sampleN]
		}
		labels = labels[labelN+spareLabels:]
		samples = samples[sampleN:]
		series = append(series, ts)
	}

	return series, true
}

func parseLabel(data []byte, label *prompb.Label) bool {
	for len(data) > 0 {
		key, value, rest, ok := nextBytes(data)
		if !ok {
			return false
		}
		data = rest

		switch key {
		case keyLabelName:
			label.Name = unsafe.String(unsafe.SliceData(value), len(value))
		case keyLabelValue:
			label.Value = unsafe.String(unsafe.SliceData(value), len(value))
		default:
			return false
		}
	}
	return true
}

func parseSample(data []byte, sample *prompb.Sample) bool {
	for len(data) > 0 {
		key, rest, ok := nextVarint(data)
		if !ok {
			return false
		}

		switch key {
		case keySampleValue:
			if len(rest) < 8 {
				return false
			}
			sample.Value = math.Float64frombits(binary.LittleEndian.Uint64(rest))
			data = rest[8:]
		case keySampleTimestamp:
			timestamp, rest, ok := nextVarint(rest)
			if !ok {
				return false
			}
			sample.Timestamp = int64(timestamp)
			data = rest
		default:
			return false
		}
	}
	return true
}

func nextVarint(data []byte) (value uint64, rest []byte, ok bool) {
	if len(data) > 0 && data[0] < 0x80 {
		return uint64(data[0]), data[1:], true
	}
	value, n := binary.Uvarint(data)
	if n <= 0 {
		return 0, nil, false
	}
	return value, data[n:], true
}

// nextBytes reads a length-delimited field. Any other wire type is reported as not ok.
func nextBytes(data []byte) (key uint64, value, rest []byte, ok bool) {
	key, data, ok = nextVarint(data)
	if !ok || key&7 != 2 {
		return 0, nil, nil, false
	}
	size, data, ok := nextVarint(data)
	if !ok || size > uint64(len(data)) {
		return 0, nil, nil, false
	}
	return key, data[:size], data[size:], true
}
