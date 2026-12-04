package router

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ccfos/nightingale/v6/center/cconf"
	"github.com/ccfos/nightingale/v6/datasource"
	"github.com/ccfos/nightingale/v6/dscache"
	"github.com/ccfos/nightingale/v6/dskit/pool"
	"github.com/ccfos/nightingale/v6/pkg/aop"
	"github.com/gin-gonic/gin"
)

type batchParallelDS struct {
	datasource.Datasource
	started chan string
	release <-chan struct{}
}

func (d batchParallelDS) QueryLog(ctx context.Context, q interface{}) ([]interface{}, int64, error) {
	select {
	case d.started <- fmt.Sprint(q):
	case <-ctx.Done():
		return nil, 0, ctx.Err()
	}
	select {
	case <-d.release:
		return []interface{}{map[string]any{"message": "other"}}, 1, nil
	case <-ctx.Done():
		return nil, 0, ctx.Err()
	}
}
func TestDorisLogBatchParallelBeforeFirstRow(t *testing.T) {
	for _, kind := range []string{"same_pool", "different_pools", "mixed", "probe"} {
		t.Run(kind, func(t *testing.T) {
			started := make(chan string, 6)
			release := make(chan struct{})
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			state := &batchStreamDB{firstRows: started, releaseFirstRows: release}
			first := batchStreamClient(t, 889901, state)
			cached, _ := pool.PoolClient.Load(first.Addr + "::")
			cached.(*sql.DB).SetMaxOpenConns(100)
			queries := []Query{streamBatchQuery("A", "SELECT 1 LIMIT 2", 889901), streamBatchQuery("B", "SELECT 2 LIMIT 2", 889901), streamBatchQuery("C", "SELECT 3 LIMIT 2", 889901)}
			clients := []datasource.Datasource{first, first, first}
			if kind == "different_pools" {
				for i := 1; i < 3; i++ {
					clients[i] = batchStreamClient(t, 889901+int64(i), state)
				}
			}
			if kind == "mixed" {
				for _, i := range []int{0, 2} {
					queries[i].DsCate = "other"
					clients[i] = batchParallelDS{started: started, release: release}
				}
			}
			if kind == "probe" {
				for i := range queries {
					queries[i].Query = map[string]any{"sql": fmt.Sprintf("SELECT %d", i+1)}
				}
			}
			rec := httptest.NewRecorder()
			engine := gin.New()
			engine.Use(aop.Recovery())
			engine.POST("/", func(c *gin.Context) {
				StreamLogQueryBatch(c, queries, LogQueryBatchStreamOptions{Concurrent: true, Prepare: func(i int) (datasource.Datasource, error) { return clients[i], nil }})
			})
			finished := make(chan struct{})
			go func() {
				defer close(finished)
				engine.ServeHTTP(rec, httptest.NewRequest("POST", "/", nil).WithContext(ctx))
			}()
			count := 0
			for count < 3 {
				select {
				case <-started:
					count++
				case <-ctx.Done():
					close(release)
					<-finished
					t.Fatalf("only %d queries reached first row concurrently", count)
				}
			}
			close(release)
			<-finished
			var body struct {
				Err string `json:"err"`
				Dat struct {
					Total int64 `json:"total"`
					List  []struct {
						Ref string `json:"ref"`
					} `json:"list"`
				} `json:"dat"`
			}
			if e := json.Unmarshal(rec.Body.Bytes(), &body); e != nil {
				t.Fatal(e)
			}
			total := int64(6)
			if kind == "mixed" {
				total = 4
			}
			if body.Err != "" || body.Dat.Total != total || len(body.Dat.List) != 3 {
				t.Fatalf("body=%s", rec.Body.Bytes())
			}
			for i, ref := range []string{"A", "B", "C"} {
				if body.Dat.List[i].Ref != ref {
					t.Fatalf("order=%+v", body.Dat.List)
				}
			}
		})
	}
}

type remoteDorisStubDS struct {
	datasource.Datasource
	rows  []interface{}
	total int64
}

func (r remoteDorisStubDS) InitClient() error {
	return nil
}

func (r remoteDorisStubDS) Equal(other datasource.Datasource) bool {
	return false
}

func (r remoteDorisStubDS) QueryLog(ctx context.Context, q interface{}) ([]interface{}, int64, error) {
	return r.rows, r.total, nil
}

type blockingRemoteDorisStubDS struct {
	datasource.Datasource
	onStart func()
	gate    <-chan struct{}
	delay   time.Duration
	rows    []interface{}
	total   int64
}

func (b blockingRemoteDorisStubDS) InitClient() error {
	return nil
}

func (b blockingRemoteDorisStubDS) Equal(other datasource.Datasource) bool {
	return false
}

func (b blockingRemoteDorisStubDS) QueryLog(ctx context.Context, q interface{}) ([]interface{}, int64, error) {
	if b.onStart != nil {
		b.onStart()
	}
	if b.delay > 0 {
		time.Sleep(b.delay)
	}
	if b.gate != nil {
		select {
		case <-b.gate:
		case <-ctx.Done():
			return nil, 0, ctx.Err()
		}
	}
	return b.rows, b.total, nil
}

func TestDorisLogBatchRemoteDatasourcePreservesOrderTotalAndBigInts(t *testing.T) {
	gin.SetMode(gin.TestMode)
	queries := []Query{
		{Ref: "A", Did: 101, DsCate: "doris", Query: map[string]any{"sql": "SELECT 1"}},
		{Ref: "B", Did: 102, DsCate: "doris.logging", Query: map[string]any{"sql": "SELECT 2"}},
		{Ref: "C", Did: 103, DsCate: "elasticsearch", Query: map[string]any{"query": "*"}},
	}
	clients := []datasource.Datasource{
		remoteDorisStubDS{
			rows:  []interface{}{map[string]any{"id": json.Number("9007199254740993"), "u": uint64(18446744073709551615)}},
			total: 1,
		},
		remoteDorisStubDS{
			rows:  []interface{}{map[string]any{"id": json.Number("9007199254740999")}},
			total: 2,
		},
		remoteDorisStubDS{
			rows:  []interface{}{map[string]any{"msg": "es-log"}},
			total: 3,
		},
	}

	for _, concurrent := range []bool{false, true} {
		rec := httptest.NewRecorder()
		engine := gin.New()
		engine.Use(aop.Recovery())
		engine.POST("/", func(c *gin.Context) {
			StreamLogQueryBatch(c, queries, LogQueryBatchStreamOptions{
				Concurrent: concurrent,
				Prepare:    func(i int) (datasource.Datasource, error) { return clients[i], nil },
			})
		})
		engine.ServeHTTP(rec, httptest.NewRequest("POST", "/", nil))

		bodyStr := rec.Body.String()
		var body struct {
			Err string `json:"err"`
			Dat struct {
				Total int64 `json:"total"`
				List  []struct {
					Ref    string           `json:"ref"`
					DsID   int64            `json:"ds_id"`
					DsCate string           `json:"ds_cate"`
					Data   []map[string]any `json:"data"`
				} `json:"list"`
			} `json:"dat"`
		}
		dec := json.NewDecoder(rec.Body)
		dec.UseNumber()
		if err := dec.Decode(&body); err != nil {
			t.Fatalf("concurrent=%v decode err=%v body=%s", concurrent, err, bodyStr)
		}
		if body.Err != "" || body.Dat.Total != 6 || len(body.Dat.List) != 3 {
			t.Fatalf("concurrent=%v unexpected body=%s", concurrent, bodyStr)
		}
		if body.Dat.List[0].Ref != "A" || body.Dat.List[1].Ref != "B" || body.Dat.List[2].Ref != "C" {
			t.Fatalf("concurrent=%v unexpected order=%+v", concurrent, body.Dat.List)
		}
		if body.Dat.List[0].Data[0]["id"] != json.Number("9007199254740993") {
			t.Fatalf("concurrent=%v lost int64 precision: %#v", concurrent, body.Dat.List[0].Data[0]["id"])
		}
		if body.Dat.List[0].Data[0]["u"] != json.Number("18446744073709551615") {
			t.Fatalf("concurrent=%v lost uint64 precision: %#v", concurrent, body.Dat.List[0].Data[0]["u"])
		}
		if body.Dat.List[1].Data[0]["id"] != json.Number("9007199254740999") {
			t.Fatalf("concurrent=%v lost doris.logging precision: %#v", concurrent, body.Dat.List[1].Data[0]["id"])
		}
	}
}

func TestQueryLogBatchDorisLoggingCacheLookup(t *testing.T) {
	gin.SetMode(gin.TestMode)
	const dsID int64 = 998801
	dscache.DsCache.Put("doris", dsID, remoteDorisStubDS{
		rows:  []interface{}{map[string]any{"msg": "from-doris-logging", "id": json.Number("9007199254740995")}},
		total: 1,
	})
	t.Cleanup(func() { dscache.DsCache.Delete("doris", dsID) })

	rt := &Router{
		Center: cconf.Center{
			AnonymousAccess: cconf.AnonymousAccess{PromQuerier: true},
		},
	}

	reqBody := []byte(fmt.Sprintf(`{"queries":[{"ref":"A","ds_id":%d,"ds_cate":"doris.logging","query":{"database":"app_db","sql":"SELECT 1"}}]}`, dsID))
	rec := httptest.NewRecorder()
	engine := gin.New()
	engine.Use(aop.Recovery())
	engine.POST("/api/n9e/log-query-batch", rt.QueryLogBatch)
	req := httptest.NewRequest(http.MethodPost, "/api/n9e/log-query-batch", bytes.NewReader(reqBody))
	req.Header.Set("Content-Type", "application/json")
	engine.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("unexpected status=%d body=%s", rec.Code, rec.Body.String())
	}
	var body struct {
		Err string `json:"err"`
		Dat struct {
			Total int64 `json:"total"`
			List  []struct {
				Ref    string           `json:"ref"`
				DsID   int64            `json:"ds_id"`
				DsCate string           `json:"ds_cate"`
				Data   []map[string]any `json:"data"`
			} `json:"list"`
		} `json:"dat"`
	}
	dec := json.NewDecoder(rec.Body)
	dec.UseNumber()
	if err := dec.Decode(&body); err != nil {
		t.Fatalf("decode failed: %v body=%s", err, rec.Body.String())
	}
	if body.Err != "" || body.Dat.Total != 1 || len(body.Dat.List) != 1 {
		t.Fatalf("unexpected response: %+v", body)
	}
	if body.Dat.List[0].DsCate != "doris.logging" {
		t.Fatalf("expected response ds_cate doris.logging, got %q", body.Dat.List[0].DsCate)
	}
	if len(body.Dat.List[0].Data) != 1 || body.Dat.List[0].Data[0]["msg"] != "from-doris-logging" {
		t.Fatalf("unexpected row data: %+v", body.Dat.List[0].Data)
	}
	if body.Dat.List[0].Data[0]["id"] != json.Number("9007199254740995") {
		t.Fatalf("lost int64 precision: %#v", body.Dat.List[0].Data[0]["id"])
	}
}

func TestDorisLogBatchRemoteDatasourceBoundedWindow(t *testing.T) {
	gin.SetMode(gin.TestMode)
	var started atomic.Int32
	gate0 := make(chan struct{})
	gate0Started := make(chan struct{})
	var gate0Once sync.Once

	queries := make([]Query, 6)
	clients := make([]datasource.Datasource, 6)
	for i := range queries {
		idx := i
		queries[i] = Query{
			Ref:    fmt.Sprintf("Q%d", i),
			Did:    int64(200 + i),
			DsCate: "doris",
			Query:  map[string]any{"sql": fmt.Sprintf("SELECT %d", i)},
		}
		var gate <-chan struct{}
		if i == 0 {
			gate = gate0
		}
		clients[i] = blockingRemoteDorisStubDS{
			onStart: func() {
				started.Add(1)
				if idx == 0 {
					gate0Once.Do(func() { close(gate0Started) })
				}
			},
			gate:  gate,
			rows:  []interface{}{map[string]any{"msg": fmt.Sprintf("r%d", i)}},
			total: 1,
		}
	}

	rec := httptest.NewRecorder()
	engine := gin.New()
	engine.Use(aop.Recovery())
	engine.POST("/", func(c *gin.Context) {
		StreamLogQueryBatch(c, queries, LogQueryBatchStreamOptions{
			Concurrent: true,
			Prepare:    func(i int) (datasource.Datasource, error) { return clients[i], nil },
		})
	})

	done := make(chan struct{})
	go func() {
		defer close(done)
		engine.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/", nil))
	}()

	select {
	case <-gate0Started:
	case <-time.After(3 * time.Second):
		close(gate0)
		<-done
		t.Fatal("query 0 did not start")
	}

	deadline := time.Now().Add(3 * time.Second)
	for started.Load() < int32(nonStreamLogBatchLimit) && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	// Give any excess goroutines a moment if the window were unbounded.
	time.Sleep(80 * time.Millisecond)
	if got := started.Load(); got != int32(nonStreamLogBatchLimit) {
		close(gate0)
		<-done
		t.Fatalf("expected bounded non-stream window %d while Q0 blocked, got started=%d", nonStreamLogBatchLimit, got)
	}

	close(gate0)
	<-done

	if started.Load() != 6 {
		t.Fatalf("expected all 6 queries to start, got %d", started.Load())
	}
	var body struct {
		Err string `json:"err"`
		Dat struct {
			Total int64 `json:"total"`
			List  []struct {
				Ref  string           `json:"ref"`
				Data []map[string]any `json:"data"`
			} `json:"list"`
		} `json:"dat"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode failed: %v body=%s", err, rec.Body.String())
	}
	if body.Err != "" || body.Dat.Total != 6 || len(body.Dat.List) != 6 {
		t.Fatalf("unexpected body=%s", rec.Body.String())
	}
	for i := 0; i < 6; i++ {
		wantRef := fmt.Sprintf("Q%d", i)
		wantMsg := fmt.Sprintf("r%d", i)
		if body.Dat.List[i].Ref != wantRef || len(body.Dat.List[i].Data) != 1 || body.Dat.List[i].Data[0]["msg"] != wantMsg {
			t.Fatalf("unexpected entry %d: %+v", i, body.Dat.List[i])
		}
	}
}

func TestQueryLogBatchNormalizesCateBeforeCheckDsPerm(t *testing.T) {
	gin.SetMode(gin.TestMode)
	const dsID int64 = 998802
	var queryCalls atomic.Int32
	stub := blockingRemoteDorisStubDS{
		onStart: func() { queryCalls.Add(1) },
		rows:    []interface{}{map[string]any{"msg": "secret"}},
		total:   1,
	}
	dscache.DsCache.Put("doris", dsID, stub)
	t.Cleanup(func() { dscache.DsCache.Delete("doris", dsID) })

	origCheck := CheckDsPerm
	t.Cleanup(func() { CheckDsPerm = origCheck })

	var seenCates []string
	var permDecision atomic.Bool
	CheckDsPerm = func(_ *gin.Context, _ int64, cate string, _ interface{}) bool {
		seenCates = append(seenCates, cate)
		return permDecision.Load()
	}

	rt := &Router{}
	engine := gin.New()
	engine.Use(aop.Recovery())
	engine.POST("/api/n9e/log-query-batch", rt.QueryLogBatch)

	// Deny padded doris.logging category when CheckDsPerm rejects it; CheckDsPerm must receive normalized "doris".
	permDecision.Store(false)
	for _, rawCate := range []string{" doris.logging ", "doris "} {
		reqBody := []byte(fmt.Sprintf(`{"queries":[{"ref":"A","ds_id":%d,"ds_cate":%q,"query":{"database":"secret_db","sql":"SELECT 1"}}]}`, dsID, rawCate))
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/api/n9e/log-query-batch", bytes.NewReader(reqBody))
		req.Header.Set("Content-Type", "application/json")
		engine.ServeHTTP(rec, req)
		if !strings.Contains(rec.Body.String(), "err:forbidden") {
			t.Fatalf("rawCate=%q expected err:forbidden, got %s", rawCate, rec.Body.String())
		}
	}
	if len(seenCates) != 2 || seenCates[0] != "doris" || seenCates[1] != "doris" {
		t.Fatalf("CheckDsPerm received unexpected cates: %+v", seenCates)
	}
	if queryCalls.Load() != 0 {
		t.Fatalf("expected zero QueryLog calls on denied requests, got %d", queryCalls.Load())
	}

	// Allow when CheckDsPerm returns true, and preserve caller's original ds_cate in response echo.
	permDecision.Store(true)
	reqBody := []byte(fmt.Sprintf(`{"queries":[{"ref":"A","ds_id":%d,"ds_cate":" doris.logging ","query":{"database":"app_db","sql":"SELECT 1"}}]}`, dsID))
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/n9e/log-query-batch", bytes.NewReader(reqBody))
	req.Header.Set("Content-Type", "application/json")
	engine.ServeHTTP(rec, req)

	var body struct {
		Err string `json:"err"`
		Dat struct {
			List []struct {
				DsCate string `json:"ds_cate"`
			} `json:"list"`
		} `json:"dat"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode failed: %v body=%s", err, rec.Body.String())
	}
	if body.Err != "" || len(body.Dat.List) != 1 || body.Dat.List[0].DsCate != " doris.logging " {
		t.Fatalf("unexpected body=%s", rec.Body.String())
	}
}

type batchStreamCaptureBrokenWriter struct {
	*httptest.ResponseRecorder
	mu         sync.Mutex
	firstFlush string
}

func (w *batchStreamCaptureBrokenWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	if w.firstFlush == "" {
		w.firstFlush = string(p)
	}
	w.mu.Unlock()
	return 0, io.ErrClosedPipe
}

func (w *batchStreamCaptureBrokenWriter) WriteString(s string) (int, error) {
	w.mu.Lock()
	if w.firstFlush == "" {
		w.firstFlush = s
	}
	w.mu.Unlock()
	return 0, io.ErrClosedPipe
}

func TestDorisLogBatchConcurrentWriteFailureNoRace(t *testing.T) {
	gin.SetMode(gin.TestMode)
	// Query 0 writes 32,764 bytes so its header, row, and endBatchQuery stay
	// buffered in the 32 KiB bufio.Writer. Query 1 then overflows the buffer
	// inside beginBatchQuery (before reading current.rows) while Query 1's
	// producer goroutine is mid-sleep and about to write current.data.
	q1Started := make(chan struct{})
	queries := []Query{
		{Ref: "A", Did: 301, DsCate: "doris", Query: map[string]any{"sql": "SELECT 1"}},
		{Ref: "B", Did: 302, DsCate: "doris", Query: map[string]any{"sql": "SELECT 2"}},
	}
	clients := []datasource.Datasource{
		blockingRemoteDorisStubDS{
			gate:  q1Started,
			rows:  []interface{}{map[string]any{"msg": strings.Repeat("a", (32<<10)-80)}},
			total: 1,
		},
		blockingRemoteDorisStubDS{
			onStart: func() { close(q1Started) },
			delay:   25 * time.Millisecond,
			rows:    []interface{}{map[string]any{"msg": "delayed"}},
			total:   1,
		},
	}

	engine := gin.New()
	engine.Use(aop.Recovery())
	engine.POST("/", func(c *gin.Context) {
		StreamLogQueryBatch(c, queries, LogQueryBatchStreamOptions{
			Concurrent: true,
			Prepare:    func(i int) (datasource.Datasource, error) { return clients[i], nil },
		})
	})

	req := httptest.NewRequest(http.MethodPost, "/", nil)
	w := &batchStreamCaptureBrokenWriter{ResponseRecorder: httptest.NewRecorder()}
	engine.ServeHTTP(w, req)

	w.mu.Lock()
	firstFlush := w.firstFlush
	w.mu.Unlock()
	if !strings.Contains(firstFlush, `"ref":"A"},{`) {
		t.Fatalf("expected failure during Query 1 beginBatchQuery after Query 0 endBatchQuery, got flush len=%d tail=%q",
			len(firstFlush), firstFlush[max(0, len(firstFlush)-64):])
	}
}

type sliceReuseStubDS struct {
	datasource.Datasource
	streamDS    dorisStreamDatasource
	queryCalls  atomic.Int32
	streamCalls atomic.Int32
}

func (s *sliceReuseStubDS) NewConn(ctx context.Context, database string) (*sql.DB, error) {
	return s.streamDS.NewConn(ctx, database)
}

func (s *sliceReuseStubDS) QueryLog(ctx context.Context, q interface{}) ([]interface{}, int64, error) {
	s.queryCalls.Add(1)
	return []interface{}{map[string]any{"msg": "non-stream"}}, 1, nil
}

func (s *sliceReuseStubDS) QueryLogStream(ctx context.Context, query interface{}, limit int64, consume func(map[string]any) error) (int64, error) {
	s.streamCalls.Add(1)
	return s.streamDS.QueryLogStream(ctx, query, limit, consume)
}

func TestStreamLogQueryBatchReusingQueriesSlice(t *testing.T) {
	gin.SetMode(gin.TestMode)
	dorisClient := batchStreamClient(t, 889910, &batchStreamDB{})
	stub := &sliceReuseStubDS{streamDS: dorisClient}

	queries := []Query{
		{
			Ref:    "A",
			Did:    889910,
			DsCate: "es",
			Query:  map[string]any{"sql": "SELECT 1 LIMIT 1"},
		},
	}

	run := func() string {
		rec := httptest.NewRecorder()
		engine := gin.New()
		engine.Use(aop.Recovery())
		engine.POST("/", func(c *gin.Context) {
			StreamLogQueryBatch(c, queries, LogQueryBatchStreamOptions{
				Concurrent: true,
				Prepare:    func(int) (datasource.Datasource, error) { return stub, nil },
			})
		})
		engine.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/", nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("unexpected status=%d body=%s", rec.Code, rec.Body.String())
		}
		return rec.Body.String()
	}

	firstBody := run()
	if stub.queryCalls.Load() != 1 || stub.streamCalls.Load() != 0 {
		t.Fatalf("first call expected QueryLog=1 QueryLogStream=0, got %d/%d body=%s",
			stub.queryCalls.Load(), stub.streamCalls.Load(), firstBody)
	}

	// Mutate caller slice from non-doris to doris.logging and reuse the same slice.
	queries[0].DsCate = " doris.logging "
	secondBody := run()
	if stub.queryCalls.Load() != 1 || stub.streamCalls.Load() != 1 {
		t.Fatalf("second call expected QueryLog=1 QueryLogStream=1, got %d/%d body=%s",
			stub.queryCalls.Load(), stub.streamCalls.Load(), secondBody)
	}
	if queries[0].DsCate != " doris.logging " {
		t.Fatalf("expected raw DsCate preserved on caller slice, got %q", queries[0].DsCate)
	}
}

func TestStreamLogQueryBatchConcurrentSliceReuseNoRace(t *testing.T) {
	gin.SetMode(gin.TestMode)
	dorisClient := batchStreamClient(t, 889911, &batchStreamDB{})
	queries := []Query{
		{Ref: "A", Did: 889911, DsCate: " doris.logging ", Query: map[string]any{"sql": "SELECT 1 LIMIT 1"}},
		{Ref: "B", Did: 889912, DsCate: "es", Query: map[string]any{"sql": "SELECT 2"}},
	}

	for _, concurrent := range []bool{false, true} {
		t.Run(fmt.Sprintf("concurrent=%v", concurrent), func(t *testing.T) {
			var wg sync.WaitGroup
			errs := make(chan string, 12)
			for g := 0; g < 12; g++ {
				wg.Add(1)
				go func() {
					defer wg.Done()
					stub := &sliceReuseStubDS{streamDS: dorisClient}
					rec := httptest.NewRecorder()
					engine := gin.New()
					engine.Use(aop.Recovery())
					engine.POST("/", func(c *gin.Context) {
						StreamLogQueryBatch(c, queries, LogQueryBatchStreamOptions{
							Concurrent: concurrent,
							Prepare:    func(int) (datasource.Datasource, error) { return stub, nil },
						})
					})
					engine.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/", nil))
					if rec.Code != http.StatusOK || stub.streamCalls.Load() != 1 || stub.queryCalls.Load() != 1 {
						errs <- fmt.Sprintf("status=%d stream=%d query=%d body=%s",
							rec.Code, stub.streamCalls.Load(), stub.queryCalls.Load(), rec.Body.String())
					}
				}()
			}
			wg.Wait()
			close(errs)
			for errMsg := range errs {
				t.Fatal(errMsg)
			}
		})
	}
}

func TestStreamLogQueryBatchLookupCatesLengthMismatch(t *testing.T) {
	gin.SetMode(gin.TestMode)
	queries := []Query{
		{Ref: "A", Did: 889913, DsCate: "doris", Query: map[string]any{"sql": "SELECT 1"}},
		{Ref: "B", Did: 889914, DsCate: "es", Query: map[string]any{"sql": "SELECT 2"}},
	}
	rec := httptest.NewRecorder()
	engine := gin.New()
	engine.Use(aop.Recovery())
	engine.POST("/", func(c *gin.Context) {
		StreamLogQueryBatch(c, queries, LogQueryBatchStreamOptions{
			LookupCates: []string{"doris"},
			Prepare:     func(int) (datasource.Datasource, error) { return nil, fmt.Errorf("should not run") },
		})
	})
	engine.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/", nil))
	if !strings.Contains(rec.Body.String(), "lookup category count does not match query count") {
		t.Fatalf("expected mismatch error in body, got %s", rec.Body.String())
	}
}
