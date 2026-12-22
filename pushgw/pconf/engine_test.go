package pconf

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestPreCheck_BlockEngineDefaults(t *testing.T) {
	config := Pushgw{
		WriterOpt:    WriterGlobalOpt{Engine: EngineBlock},
		Writers:      []WriterOptions{{}, {Concurrency: 3, MaxIdleConnsPerHost: 5}},
		KafkaWriters: []KafkaWriterOptions{{}},
	}
	config.PreCheck()

	opt := config.WriterOpt
	require.Equal(t, 10000, opt.QueuePopSize)
	require.Equal(t, 4<<20, opt.MaxBlockBytes)
	require.Equal(t, int64(1000), opt.FlushIntervalMs)
	require.GreaterOrEqual(t, opt.MaxQueueBytes, int64(128<<20))
	require.LessOrEqual(t, opt.MaxQueueBytes, int64(2<<30))

	concurrency := config.Writers[0].Concurrency
	require.GreaterOrEqual(t, concurrency, 16)
	require.LessOrEqual(t, concurrency, 64)
	require.Equal(t, concurrency, config.Writers[0].HTTPTransport.MaxIdleConnsPerHost)
	require.Equal(t, concurrency, config.KafkaWriters[0].Concurrency)
	require.Equal(t, 3, config.Writers[1].Concurrency)
	require.Equal(t, 5, config.Writers[1].HTTPTransport.MaxIdleConnsPerHost)
}

func TestPreCheck_BlockEngineKeepsExplicitOptions(t *testing.T) {
	config := Pushgw{WriterOpt: WriterGlobalOpt{Engine: EngineBlock, QueuePopSize: 7, MaxBlockBytes: 8, FlushIntervalMs: 9, MaxQueueBytes: 10}}
	config.PreCheck()
	require.Equal(t, 7, config.WriterOpt.QueuePopSize)
	require.Equal(t, 8, config.WriterOpt.MaxBlockBytes)
	require.Equal(t, int64(9), config.WriterOpt.FlushIntervalMs)
	require.Equal(t, int64(10), config.WriterOpt.MaxQueueBytes)
}
