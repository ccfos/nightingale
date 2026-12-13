// Package siteevent registers an optional center-owned projection of native alert candidates.
package siteevent

import "context"

type sinkKey struct{}

type Sink func(context.Context, int64, int64, []int64) error

func WithSink(ctx context.Context, sink Sink) context.Context {
	return context.WithValue(ctx, sinkKey{}, sink)
}

func FromContext(ctx context.Context) Sink {
	sink, _ := ctx.Value(sinkKey{}).(Sink)
	return sink
}
