package prom

import (
	"crypto/tls"
	"fmt"
	"net"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/ccfos/nightingale/v6/models"
	"github.com/ccfos/nightingale/v6/pkg/ctx"
	"github.com/ccfos/nightingale/v6/pkg/poster"
	"github.com/ccfos/nightingale/v6/pkg/prom"

	"github.com/prometheus/client_golang/api"
	"github.com/toolkits/pkg/logger"
)

func NewPromClient(ctx *ctx.Context) *PromClientMap {
	return NewPromClientOfEngine(ctx, "")
}

// NewPromClientOfEngine 额外记录本进程所属的告警引擎集群：非 center 进程上，
// 关联其他引擎集群的数据源不使用 internal_addr，改用中心 URL（见 loadFromDatabase）。
func NewPromClientOfEngine(ctx *ctx.Context, engineName string) *PromClientMap {
	pc := NewPromClientMap(ctx, engineName)
	pc.InitReader()
	return pc
}

// NewPromClientMap constructs a PromClientMap without starting the background
// polling loop. Callers can trigger loads on demand via SyncOnce.
func NewPromClientMap(ctx *ctx.Context, engineName string) *PromClientMap {
	return &PromClientMap{
		ReaderClients: make(map[int64]prom.API),
		WriterClients: make(map[int64]prom.WriterType),
		options:       make(map[int64]PromOption),
		ctx:           ctx,
		engineName:    engineName,
	}
}

func (pc *PromClientMap) InitReader() error {
	go func() {
		for {
			pc.loadFromDatabase()
			time.Sleep(time.Second)
		}
	}()
	return nil
}

// SyncOnce reloads Prometheus/Loki datasource clients immediately so newly
// created or edited datasources are ready for queries without waiting for the
// next 1-second background tick. Safe to call on nil or uninitialized stubs.
func (pc *PromClientMap) SyncOnce() {
	if pc == nil || pc.ctx == nil || (pc.ctx.IsCenter && pc.ctx.DB == nil) {
		return
	}
	pc.loadFromDatabase()
}

func (pc *PromClientMap) loadFromDatabase() {
	if pc == nil || pc.ctx == nil || (pc.ctx.IsCenter && pc.ctx.DB == nil) {
		return
	}
	pc.syncMu.Lock()
	defer pc.syncMu.Unlock()
	var datasources []*models.Datasource
	var err error
	if !pc.ctx.IsCenter {
		datasources, err = poster.GetByUrls[[]*models.Datasource](pc.ctx, "/v1/n9e/datasources?typ="+models.PROMETHEUS)
		if err != nil {
			logger.Errorf("failed to get datasources, error: %v", err)
			return
		}
		lokiDatasource, err := poster.GetByUrls[[]*models.Datasource](pc.ctx, "/v1/n9e/datasources?typ="+models.LOKI)
		datasources = append(datasources, lokiDatasource...)
		if err != nil {
			logger.Errorf("failed to get datasources, error: %v", err)
			return
		}
		for i := 0; i < len(datasources); i++ {
			if err := datasources[i].Decrypt(); err != nil {
				logger.Errorf("decrypt datasource %+v fail: %v", datasources[i], err)
				continue
			}
			datasources[i].FE2DB()
		}
	} else {
		datasources, err = models.GetDatasourcesGetsBy(pc.ctx, models.PROMETHEUS, "", "", "")
		if err != nil {
			logger.Errorf("failed to get datasources, error: %v", err)
			return
		}
		lokiDatasource, err := models.GetDatasourcesGetsBy(pc.ctx, models.LOKI, "", "", "")
		datasources = append(datasources, lokiDatasource...)
		if err != nil {
			logger.Errorf("failed to get datasources, error: %v", err)
			return
		}
	}

	newCluster := make(map[int64]struct{})
	for _, ds := range datasources {
		dsId := ds.Id
		var header []string
		if len(ds.HTTPJson.Headers) > 0 {
			keys := make([]string, 0, len(ds.HTTPJson.Headers))
			for k := range ds.HTTPJson.Headers {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			header = make([]string, 0, len(keys)*2)
			for _, k := range keys {
				header = append(header, k, ds.HTTPJson.Headers[k])
			}
		}

		var writeAddr string
		var internalAddr string
		for k, v := range ds.SettingsJson {
			if strings.Contains(k, "write_addr") {
				writeAddr = strings.TrimSpace(v.(string))
			} else if strings.Contains(k, "internal_addr") && v.(string) != "" {
				internalAddr = strings.TrimSpace(v.(string))
			}
		}

		po := PromOption{
			ClusterName:         ds.Name,
			Url:                 strings.TrimSpace(ds.HTTPJson.Url),
			WriteAddr:           writeAddr,
			BasicAuthUser:       ds.AuthJson.BasicAuthUser,
			BasicAuthPass:       ds.AuthJson.BasicAuthPassword,
			Timeout:             ds.HTTPJson.Timeout,
			DialTimeout:         ds.HTTPJson.DialTimeout,
			MaxIdleConnsPerHost: ds.HTTPJson.MaxIdleConnsPerHost,
			Headers:             header,
			TLS:                 ds.HTTPJson.TLS,
		}

		if internalAddr != "" && !pc.ctx.IsCenter && !models.DatasourceOfOtherEngine(pc.engineName, ds.ClusterName) {
			// internal addr is set, use internal addr when edge mode.
			// 关联其他引擎集群的数据源是被本引擎的规则跨机房查询的，它的内网地址通常不通，继续用中心 URL
			po.Url = internalAddr
		}

		newCluster[dsId] = struct{}{}
		if pc.IsNil(dsId) {
			// first time
			if err = pc.setClientFromPromOption(dsId, po); err != nil {
				logger.Errorf("failed to setClientFromPromOption po:%+v err:%v", po, err)
				continue
			}

			logger.Infof("setClientFromPromOption success, datasourceId: %d", dsId)
			pc.setOption(dsId, po)
			PromOptions.Set(dsId, po)
			continue
		}

		localPo, has := pc.getOption(dsId)
		if !has || !localPo.Equal(po) {
			if err = pc.setClientFromPromOption(dsId, po); err != nil {
				logger.Errorf("failed to setClientFromPromOption: %v", err)
				continue
			}

			pc.setOption(dsId, po)
			PromOptions.Set(dsId, po)
		}
	}

	// delete useless cluster
	oldIds := pc.GetDatasourceIds()
	for _, oldId := range oldIds {
		if _, has := newCluster[oldId]; !has {
			pc.Del(oldId)
			PromOptions.Del(oldId)
			logger.Info("delete cluster: ", oldId)
		}
	}
}

func (pc *PromClientMap) newReaderClientFromPromOption(po PromOption) (api.Client, error) {
	tlsConfig, err := po.TLS.TLSConfig()
	if err != nil {
		return nil, fmt.Errorf("failed to create TLS config: %v", err)
	}

	return api.NewClient(api.Config{
		Address:      po.Url,
		RoundTripper: newPromTransport(po, tlsConfig),
	})
}

func (pc *PromClientMap) newWriterClientFromPromOption(po PromOption) (api.Client, error) {
	tlsConfig, err := po.TLS.TLSConfig()
	if err != nil {
		return nil, fmt.Errorf("failed to create TLS config: %v", err)
	}

	return api.NewClient(api.Config{
		Address:      po.WriteAddr,
		RoundTripper: newPromTransport(po, tlsConfig),
	})
}

// promIdleConnTimeout retires pooled connections before common server-side
// idle timeouts (VictoriaMetrics 60s, nginx 75s). Otherwise a connection idle
// for exactly that long can be reused just as the server closes it, and the
// query POST, which Go does not retry, fails with "connection reset by peer".
const promIdleConnTimeout = 30 * time.Second

func newPromTransport(po PromOption, tlsConfig *tls.Config) *http.Transport {
	return &http.Transport{
		TLSClientConfig: tlsConfig,
		Proxy:           http.ProxyFromEnvironment,
		DialContext: (&net.Dialer{
			Timeout: time.Duration(po.DialTimeout) * time.Millisecond,
		}).DialContext,
		ResponseHeaderTimeout: time.Duration(po.Timeout) * time.Millisecond,
		MaxIdleConnsPerHost:   po.MaxIdleConnsPerHost,
		IdleConnTimeout:       promIdleConnTimeout,
	}
}

func (pc *PromClientMap) setClientFromPromOption(datasourceId int64, po PromOption) error {
	if datasourceId < 0 {
		return fmt.Errorf("argument clusterName is blank")
	}

	if po.Url == "" {
		return fmt.Errorf("prometheus url is blank")
	}

	readerCli, err := pc.newReaderClientFromPromOption(po)
	if err != nil {
		return fmt.Errorf("failed to newClientFromPromOption: %v", err)
	}

	reader := prom.NewAPI(readerCli, prom.ClientOptions{
		BasicAuthUser: po.BasicAuthUser,
		BasicAuthPass: po.BasicAuthPass,
		Headers:       po.Headers,
	})

	writerCli, err := pc.newWriterClientFromPromOption(po)
	if err != nil {
		return fmt.Errorf("failed to newClientFromPromOption: %v", err)
	}

	w := prom.NewWriter(writerCli, prom.ClientOptions{
		Url:           po.WriteAddr,
		BasicAuthUser: po.BasicAuthUser,
		BasicAuthPass: po.BasicAuthPass,
		Headers:       po.Headers,
	})

	logger.Debugf("setClientFromPromOption: %d, %+v", datasourceId, po)
	pc.Set(datasourceId, reader, w)

	return nil
}
