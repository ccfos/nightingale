package router

import (
	"context"
	"database/sql"
	"encoding/json"
	"math"
	"strings"

	"github.com/ccfos/nightingale/v6/datasource"
	"github.com/ccfos/nightingale/v6/datasource/doris"
	doriskit "github.com/ccfos/nightingale/v6/dskit/doris"
	dskittypes "github.com/ccfos/nightingale/v6/dskit/types"
	"github.com/ccfos/nightingale/v6/pkg/logx"
	"github.com/gin-gonic/gin"
	"github.com/mitchellh/mapstructure"
	"golang.org/x/sync/errgroup"
)

func isDorisLogCate(cate string) bool {
	return strings.TrimSuffix(strings.TrimSpace(cate), ".logging") == doris.DorisType
}

type dorisStreamDatasource interface {
	NewConn(ctx context.Context, database string) (*sql.DB, error)
	QueryLogStream(ctx context.Context, query interface{}, limit int64, consume func(map[string]any) error) (int64, error)
}

// LogQueryBatchStreamOptions preserves each entry point's preparation,
// query-error messages and execution policy while sharing the streaming engine.
// Prepare runs for every query before any query starts or response is written.
type LogQueryBatchStreamOptions struct {
	Prepare    func(int) (datasource.Datasource, error)
	QueryError func(int, error) error
	Concurrent bool
}

// StreamLogQueryBatch writes the existing grouped JSON response, reading Doris
// rows incrementally. Other datasources keep their existing QueryLog contract.
func StreamLogQueryBatch(c *gin.Context, queries []Query, options LogQueryBatchStreamOptions) {
	response := NewLogQueryResponse(c)
	clients := make([]datasource.Datasource, len(queries))
	contexts := make([]context.Context, len(queries))
	operator := ginUser(c)
	for i, q := range queries {
		plug, err := options.Prepare(i)
		if err != nil {
			response.Fail(err)
			return
		}
		clients[i] = plug
		contexts[i] = withCallContext(c.Request.Context(), q.Did, operator)
	}
	formatError := func(i int, err error) error {
		if err == nil {
			return nil
		}
		logx.Warningf(contexts[i], "query data error: %v query:%v", err, queries[i])
		if options.QueryError != nil {
			return options.QueryError(i, err)
		}
		return err
	}
	var total int64
	if options.Concurrent {
		var err error
		total, err = streamLogBatchConcurrently(c.Request.Context(), response, queries, clients, contexts, formatError)
		if err != nil {
			response.Fail(err)
			return
		}
	} else {
		for i, q := range queries {
			n, err := writeLogBatchQuery(response, q, func(visit func(map[string]any) error) ([]any, int64, error) {
				data, count, err := readLogBatchQuery(contexts[i], q, clients[i], visit)
				return data, count, formatError(i, err)
			})
			if err != nil {
				response.Fail(err)
				return
			}
			total += n
		}
	}
	if err := response.Finish(total, nil); err != nil {
		response.Fail(err)
	}
}

func readLogBatchQuery(ctx context.Context, q Query, client datasource.Datasource, visit func(map[string]any) error) ([]any, int64, error) {
	if isDorisLogCate(q.DsCate) {
		if ds, ok := client.(dorisStreamDatasource); ok {
			count, err := ds.QueryLogStream(ctx, q.Query, math.MaxInt64, visit)
			return nil, count, err
		}
	}
	return client.QueryLog(ctx, q.Query)
}

func writeLogBatchQuery(response *LogQueryResponse, q Query, read func(func(map[string]any) error) ([]any, int64, error)) (int64, error) {
	isDoris := isDorisLogCate(q.DsCate)
	if isDoris {
		if err := response.beginBatchQuery(q); err != nil {
			return 0, err
		}
	}
	data, total, err := read(response.Row)
	if err != nil {
		return 0, err
	}
	if isDoris {
		for _, item := range data {
			if row, ok := item.(map[string]any); ok {
				if err := response.Row(row); err != nil {
					return 0, err
				}
			} else {
				encoded, err := json.Marshal(item)
				if err != nil {
					return 0, err
				}
				if _, err := response.Write(encoded); err != nil {
					return 0, err
				}
			}
		}
		err = response.endBatchQuery()
	} else {
		err = response.Row(map[string]any{"ref": q.Ref, "ds_id": q.Did, "ds_cate": q.DsCate, "data": data})
	}
	return total, err
}

func streamLogBatchConcurrently(ctx context.Context, response *LogQueryResponse, queries []Query, clients []datasource.Datasource, contexts []context.Context, formatError func(int, error) error) (int64, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	group, queryCtx := errgroup.WithContext(ctx)
	type result struct {
		rows  chan map[string]any
		data  []any
		total int64
		err   error
	}
	results := make([]result, len(queries))
	orderedContexts := make([]context.Context, len(queries))
	finish := make([]func(), len(queries))
	var order doriskit.StreamOrder
	defer func() {
		for _, done := range finish {
			if done != nil {
				done()
			}
		}
	}()
	for i, q := range queries {
		cc, _ := dskittypes.CallContextFromCtx(contexts[i])
		orderedContexts[i] = dskittypes.WithCallContext(queryCtx, cc)
		if !isDorisLogCate(q.DsCate) {
			continue
		}
		ds, ok := clients[i].(dorisStreamDatasource)
		if !ok {
			continue
		}
		var param doris.QueryParam
		if err := mapstructure.Decode(q.Query, &param); err != nil {
			return 0, formatError(i, err)
		}
		pool, err := ds.NewConn(queryCtx, param.Database)
		if err != nil {
			return 0, formatError(i, err)
		}
		orderedContexts[i], finish[i] = order.Context(orderedContexts[i], pool)
	}
	for i, q := range queries {
		results[i].rows = make(chan map[string]any)
		current := &results[i]
		group.Go(func() error {
			defer close(current.rows)
			if finish[i] != nil {
				defer finish[i]()
			}
			data, total, err := readLogBatchQuery(orderedContexts[i], q, clients[i], func(row map[string]any) error {
				select {
				case current.rows <- row:
					return nil
				case <-queryCtx.Done():
					return queryCtx.Err()
				}
			})
			current.data, current.total, current.err = data, total, err
			return formatError(i, err)
		})
	}
	var total int64
	for i, q := range queries {
		current := &results[i]
		n, err := writeLogBatchQuery(response, q, func(visit func(map[string]any) error) ([]any, int64, error) {
			for row := range current.rows {
				if err := visit(row); err != nil {
					cancel()
					_ = group.Wait()
					return nil, 0, err
				}
			}
			if current.err != nil {
				return nil, 0, group.Wait()
			}
			return current.data, current.total, nil
		})
		if err != nil {
			cancel()
			_ = group.Wait()
			return 0, err
		}
		total += n
	}
	return total, group.Wait()
}
