package router

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httputil"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ccfos/nightingale/v6/pkg/ginx"
	"github.com/ccfos/nightingale/v6/pkg/logx"
	"github.com/ccfos/nightingale/v6/pkg/poster"
	pkgprom "github.com/ccfos/nightingale/v6/pkg/prom"
	"github.com/ccfos/nightingale/v6/prom"
	"github.com/gin-gonic/gin"
	"github.com/prometheus/common/model"
	"github.com/toolkits/pkg/logger"
	"github.com/toolkits/pkg/net/httplib"
)

type QueryFormItem struct {
	Start int64  `json:"start" binding:"required"`
	End   int64  `json:"end" binding:"required"`
	Step  int64  `json:"step" binding:"required"`
	Query string `json:"query" binding:"required"`
}

type BatchQueryForm struct {
	DatasourceId int64           `json:"datasource_id" binding:"required"`
	Queries      []QueryFormItem `json:"queries" binding:"required"`
}

// NativeProxyPolicy lets an embedder enforce per-datasource rules on signed-in
// page requests. Shared dashboards and service credentials keep their own policy.
type NativeProxyPolicy struct {
	Applies func(int64) bool
	Proxy   gin.HandlerFunc
}

func (rt *Router) prepareNativeProxyPolicy(c *gin.Context, id int64) bool {
	_, shared := boardTokenBid(c)
	if shared || rt.Center.AnonymousAccess.PromQuerier || rt.NativeProxyPolicy == nil || !rt.NativeProxyPolicy.Applies(id) {
		return false
	}
	// The native page routes historically load only the authenticated username.
	if _, ok := c.Get("user"); !ok {
		rt.loadRequestUser(c)
	}
	return true
}

func (rt *Router) pageDatasourceProxy(c *gin.Context) {
	if rt.prepareNativeProxyPolicy(c, ginx.UrlParamInt64(c, "id")) {
		rt.NativeProxyPolicy.Proxy(c)
		return
	}
	rt.dsProxy(c)
}

func (rt *Router) checkPromBatchPermission(c *gin.Context, dsID int64) {
	rt.checkBoardTokenDsPerm(c, dsID)
	if rt.prepareNativeProxyPolicy(c, dsID) && !CheckDsPerm(c, dsID, "prometheus", nil) {
		ginx.Bomb(http.StatusForbidden, "no permission")
	}
}

func (rt *Router) promBatchQueryRange(c *gin.Context) {
	var f BatchQueryForm
	ginx.Dangerous(c.BindJSON(&f))
	rt.checkPromBatchPermission(c, f.DatasourceId)

	lst, err := PromBatchQueryRange(c.Request.Context(), rt.PromClients, f)
	ginx.NewRender(c).Data(lst, err)
}

func PromBatchQueryRange(ctx context.Context, pc *prom.PromClientMap, f BatchQueryForm) ([]model.Value, error) {
	var lst []model.Value

	cli := pc.GetCli(f.DatasourceId)
	if cli == nil {
		logx.Warningf(ctx, "no such datasource id: %d", f.DatasourceId)
		return lst, fmt.Errorf("no such datasource id: %d", f.DatasourceId)
	}

	for _, item := range f.Queries {
		r := pkgprom.Range{
			Start: time.Unix(item.Start, 0),
			End:   time.Unix(item.End, 0),
			Step:  time.Duration(item.Step) * time.Second,
		}

		resp, _, err := cli.QueryRange(ctx, item.Query, r)
		if err != nil {
			logx.Warningf(ctx, "query range error: query:%s err:%v", item.Query, err)
			return lst, err
		}

		lst = append(lst, resp)
	}
	return lst, nil
}

type BatchInstantForm struct {
	DatasourceId int64             `json:"datasource_id" binding:"required"`
	Queries      []InstantFormItem `json:"queries" binding:"required"`
}

type InstantFormItem struct {
	Time  int64  `json:"time" binding:"required"`
	Query string `json:"query" binding:"required"`
}

func (rt *Router) promBatchQueryInstant(c *gin.Context) {
	var f BatchInstantForm
	ginx.Dangerous(c.BindJSON(&f))
	rt.checkPromBatchPermission(c, f.DatasourceId)

	lst, err := PromBatchQueryInstant(c.Request.Context(), rt.PromClients, f)
	ginx.NewRender(c).Data(lst, err)
}

func PromBatchQueryInstant(ctx context.Context, pc *prom.PromClientMap, f BatchInstantForm) ([]model.Value, error) {
	var lst []model.Value

	cli := pc.GetCli(f.DatasourceId)
	if cli == nil {
		logx.Warningf(ctx, "no such datasource id: %d", f.DatasourceId)
		return lst, fmt.Errorf("no such datasource id: %d", f.DatasourceId)
	}

	for _, item := range f.Queries {
		resp, _, err := cli.Query(ctx, item.Query, time.Unix(item.Time, 0))
		if err != nil {
			logx.Warningf(ctx, "query instant error: query:%s err:%v", item.Query, err)
			return lst, err
		}

		lst = append(lst, resp)
	}
	return lst, nil
}

func (rt *Router) dsProxy(c *gin.Context) {
	dsId := ginx.UrlParamInt64(c, "id")

	if _, ok := boardTokenBid(c); ok {
		// 分享 token 态：数据源须属于板内集合，且仅放行只读查询路径，
		// 避免匿名请求经全反代的 proxy 触达写/管理类端点
		rt.checkBoardTokenDsPerm(c, dsId)
		if !IsReadOnlyProxyPath(c.Request.Method, c.Param("url")) {
			ginx.Bomb(http.StatusForbidden, "proxy path is not allowed for anonymous dashboard sharing")
		}
		// __token 只用于本服务鉴权，不应随反代透传给上游数据源（会进其访问日志）
		if q := c.Request.URL.Query(); q.Get("__token") != "" {
			q.Del("__token")
			c.Request.URL.RawQuery = q.Encode()
		}
	}

	ds := rt.DatasourceCache.GetById(dsId)

	if ds == nil {
		c.String(http.StatusBadRequest, "no such datasource")
		return
	}

	logProxyAccess(c, ds.Id, ds.PluginType, ds.Category)

	target, err := ds.HTTPJson.ParseUrl()
	if err != nil {
		c.String(http.StatusInternalServerError, "invalid urls: %s", ds.HTTPJson.GetUrls())
		return
	}

	director := func(req *http.Request) {
		req.URL.Scheme = target.Scheme
		req.URL.Host = target.Host
		req.Host = target.Host

		req.Header.Set("Host", target.Host)

		// fe request e.g. /api/n9e/proxy/:id/*
		arr := strings.Split(req.URL.Path, "/")
		if len(arr) < 6 {
			c.String(http.StatusBadRequest, "invalid url path")
			return
		}

		req.URL.Path = strings.TrimRight(target.Path, "/") + "/" + strings.Join(arr[5:], "/")
		if target.RawQuery == "" || req.URL.RawQuery == "" {
			req.URL.RawQuery = target.RawQuery + req.URL.RawQuery
		} else {
			req.URL.RawQuery = target.RawQuery + "&" + req.URL.RawQuery
		}

		if _, ok := req.Header["User-Agent"]; !ok {
			req.Header.Set("User-Agent", "")
		}

		if ds.AuthJson.BasicAuthUser != "" {
			req.SetBasicAuth(ds.AuthJson.BasicAuthUser, ds.AuthJson.BasicAuthPassword)
		} else {
			req.Header.Del("Authorization")
		}

		headerCount := len(ds.HTTPJson.Headers)
		if headerCount > 0 {
			for key, value := range ds.HTTPJson.Headers {
				req.Header.Set(key, value)
				if key == "Host" {
					req.Host = value
				}
			}
		}
	}

	errFunc := func(w http.ResponseWriter, r *http.Request, err error) {
		http.Error(w, err.Error(), http.StatusBadGateway)
	}

	transport, has := transportGet(dsId, ds.UpdatedAt)
	if !has {
		// 使用 TLS 配置（支持 mTLS）
		tlsConfig, err := ds.HTTPJson.TLS.TLSConfig()
		if err != nil {
			c.String(http.StatusInternalServerError, "failed to create TLS config: %s", err.Error())
			return
		}

		transport = &http.Transport{
			TLSClientConfig: tlsConfig,
			Proxy:           http.ProxyFromEnvironment,
			DialContext: (&net.Dialer{
				Timeout: time.Duration(ds.HTTPJson.DialTimeout) * time.Millisecond,
			}).DialContext,
			ResponseHeaderTimeout: time.Duration(ds.HTTPJson.Timeout) * time.Millisecond,
			MaxIdleConnsPerHost:   ds.HTTPJson.MaxIdleConnsPerHost,
		}
		transportPut(dsId, ds.UpdatedAt, transport)
	}

	modifyResponse := func(r *http.Response) error {
		if r.StatusCode == http.StatusUnauthorized {
			logx.Warningf(c.Request.Context(), "proxy path:%s unauthorized access ", c.Request.URL.Path)
			return fmt.Errorf("unauthorized access")
		}

		return nil
	}

	proxy := &httputil.ReverseProxy{
		Director:       director,
		Transport:      transport,
		ErrorHandler:   errFunc,
		ModifyResponse: modifyResponse,
	}

	proxy.ServeHTTP(c.Writer, c.Request)

}

// logProxyAccess audits datasource reverse-proxy requests (VictoriaLogs / ES /
// Loki log queries and the like) with the caller's username and query payload,
// so operators can see who queried what before tightening permissions. See
// logQueryAccess.
//
// dsProxy sits on several Any("/proxy/...") / Any("/prometheus/...") routes, so
// this must not defeat httputil.ReverseProxy's streaming: it peeks at most
// maxLogBody bytes for the log line, then splices that prefix back in front of
// the untouched remainder via io.MultiReader so the proxy keeps streaming the
// rest of the body instead of buffering it whole. A mid-read error is not
// swallowed — the prefix is still spliced back (so the proxy forwards the same,
// still-failing body rather than a silently truncated one) and the body is
// reported as an error in the log rather than logged as if complete.
func logProxyAccess(c *gin.Context, dsID int64, cate, category string) {
	const maxLogBody = 2048
	var body string
	if c.Request.Body != nil {
		orig := c.Request.Body
		// Read one extra byte so an over-limit body still renders as truncated.
		prefix, err := io.ReadAll(io.LimitReader(orig, maxLogBody+1))
		c.Request.Body = io.NopCloser(io.MultiReader(bytes.NewReader(prefix), orig))
		if err != nil {
			body = fmt.Sprintf("<body read error: %v>", err)
		} else {
			body = marshalForLog(string(prefix))
		}
	}
	logx.Infof(c.Request.Context(), "[log_query_access] user=%s client=%s ds_id=%d cate=%s category=%s path=%s rawquery=%s body=%s",
		queryAccessUser(c), c.ClientIP(), dsID, cate, category, c.Request.URL.Path, c.Request.URL.RawQuery, body)
}

var (
	transports     = map[int64]http.RoundTripper{}
	updatedAts     = map[int64]int64{}
	transportsLock = &sync.Mutex{}
)

func transportGet(dsid, newUpdatedAt int64) (http.RoundTripper, bool) {
	transportsLock.Lock()
	defer transportsLock.Unlock()

	tran, has := transports[dsid]
	if !has {
		return nil, false
	}

	oldUpdateAt, has := updatedAts[dsid]
	if !has {
		oldtran := tran.(*http.Transport)
		oldtran.CloseIdleConnections()
		delete(transports, dsid)
		return nil, false
	}

	if oldUpdateAt != newUpdatedAt {
		oldtran := tran.(*http.Transport)
		oldtran.CloseIdleConnections()
		delete(transports, dsid)
		delete(updatedAts, dsid)
		return nil, false
	}

	return tran, has
}

func transportPut(dsid, updatedat int64, tran http.RoundTripper) {
	transportsLock.Lock()
	transports[dsid] = tran
	updatedAts[dsid] = updatedat
	transportsLock.Unlock()
}

const (
	DatasourceTypePrometheus      = "Prometheus"
	DatasourceTypeVictoriaMetrics = "VictoriaMetrics"
)

type deleteDatasourceSeriesForm struct {
	DatasourceID int64    `json:"datasource_id"`
	Match        []string `json:"match"`
	Start        string   `json:"start"`
	End          string   `json:"end"`
}

func (rt *Router) deleteDatasourceSeries(c *gin.Context) {
	var ddsf deleteDatasourceSeriesForm
	ginx.BindJSON(c, &ddsf)
	ds := rt.DatasourceCache.GetById(ddsf.DatasourceID)

	if ds == nil {
		ginx.Bomb(http.StatusBadRequest, "no such datasource")
		return
	}

	// Get datasource type, now only support prometheus and victoriametrics
	datasourceType, ok := ds.SettingsJson["prometheus.tsdb_type"]
	if !ok {
		ginx.Bomb(http.StatusBadRequest, "datasource type not found, please check your datasource settings")
		return
	}

	target, err := ds.HTTPJson.ParseUrl()
	if err != nil {
		ginx.Bomb(http.StatusInternalServerError, "invalid urls: %s", ds.HTTPJson.GetUrls())
		return
	}

	timeout := time.Duration(ds.HTTPJson.DialTimeout) * time.Millisecond
	matchQueries := make([]string, 0)
	for _, match := range ddsf.Match {
		matchQueries = append(matchQueries, fmt.Sprintf("match[]=%s", match))
	}
	matchQuery := strings.Join(matchQueries, "&")

	switch datasourceType {
	case DatasourceTypePrometheus:
		// Prometheus delete api need POST method
		// https://prometheus.io/docs/prometheus/latest/querying/api/#delete-series
		url := fmt.Sprintf("http://%s/api/v1/admin/tsdb/delete_series?%s&start=%s&end=%s", target.Host, matchQuery, ddsf.Start, ddsf.End)
		go func() {
			resp, _, err := poster.PostJSON(url, timeout, nil)
			if err != nil {
				logger.Errorf("delete series error datasource_id: %d, datasource_name: %s, match: %s, start: %s, end: %s, err: %v",
					ddsf.DatasourceID, ds.Name, ddsf.Match, ddsf.Start, ddsf.End, err)
				return
			}
			logger.Infof("delete datasource series datasource_id: %d, datasource_name: %s, match: %s, start: %s, end: %s, respBody: %s",
				ddsf.DatasourceID, ds.Name, ddsf.Match, ddsf.Start, ddsf.End, string(resp))
		}()
	case DatasourceTypeVictoriaMetrics:
		// Delete API doesn’t support the deletion of specific time ranges.
		// Refer: https://docs.victoriametrics.com/victoriametrics/single-server-victoriametrics/#how-to-delete-time-series
		var url string
		// Check VictoriaMetrics is single node or cluster
		// Cluster will have /select/<accountID>/prometheus pattern
		re := regexp.MustCompile(`/select/(\d+)/prometheus`)
		matches := re.FindStringSubmatch(ds.HTTPJson.Url)
		if len(matches) > 0 && matches[1] != "" {
			accountID, err := strconv.Atoi(matches[1])
			if err != nil {
				ginx.Bomb(http.StatusInternalServerError, "invalid accountID: %s", matches[1])
			}
			url = fmt.Sprintf("http://%s/delete/%d/prometheus/api/v1/admin/tsdb/delete_series?%s", target.Host, accountID, matchQuery)
		} else {
			url = fmt.Sprintf("http://%s/api/v1/admin/tsdb/delete_series?%s", target.Host, matchQuery)
		}
		go func() {
			resp, err := httplib.Get(url).SetTimeout(timeout).Response()
			if err != nil {
				logger.Errorf("delete series failed | datasource_id: %d, datasource_name: %s, match: %s, start: %s, end: %s, err: %v",
					ddsf.DatasourceID, ds.Name, ddsf.Match, ddsf.Start, ddsf.End, err)
				return
			}
			logger.Infof("sending delete series request | datasource_id: %d, datasource_name: %s, match: %s, start: %s, end: %s, respBody: %s",
				ddsf.DatasourceID, ds.Name, ddsf.Match, ddsf.Start, ddsf.End, resp.Body)
		}()
	default:
		ginx.Bomb(http.StatusBadRequest, "not support delete series yet")
	}

	ginx.NewRender(c).Data(nil, nil)
}
