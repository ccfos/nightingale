package prom

import (
	"crypto/tls"
	"fmt"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/ccfos/nightingale/v6/models"
	"github.com/ccfos/nightingale/v6/pkg/ctx"
	"github.com/ccfos/nightingale/v6/pkg/dsauth"
	"github.com/ccfos/nightingale/v6/pkg/poster"
	"github.com/ccfos/nightingale/v6/pkg/prom"

	"github.com/prometheus/client_golang/api"
	"github.com/toolkits/pkg/logger"
)

func NewPromClient(ctx *ctx.Context) *PromClientMap {
	pc := &PromClientMap{
		ReaderClients: make(map[int64]prom.API),
		WriterClients: make(map[int64]prom.WriterType),
		ctx:           ctx,
	}
	pc.InitReader()
	return pc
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

func (pc *PromClientMap) loadFromDatabase() {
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
		for k, v := range ds.HTTPJson.Headers {
			header = append(header, k)
			header = append(header, v)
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

		auth := ds.AuthJson.Normalize()
		po := PromOption{
			ClusterName:         ds.Name,
			Url:                 strings.TrimSpace(ds.HTTPJson.Url),
			WriteAddr:           writeAddr,
			BasicAuthUser:       auth.BasicAuthUser,
			BasicAuthPass:       auth.BasicAuthPassword,
			Auth:                auth.Config,
			Timeout:             ds.HTTPJson.Timeout,
			DialTimeout:         ds.HTTPJson.DialTimeout,
			MaxIdleConnsPerHost: ds.HTTPJson.MaxIdleConnsPerHost,
			Headers:             header,
			TLS:                 ds.HTTPJson.TLS,
		}

		if internalAddr != "" && !pc.ctx.IsCenter {
			// internal addr is set, use internal addr when edge mode
			po.Url = internalAddr
		}

		if err = dsauth.Validate(po.Auth); err != nil {
			logger.Errorf("datasource id=%d name=%s auth validation failed: %v", dsId, ds.Name, err)
			continue
		}

		newCluster[dsId] = struct{}{}
		if pc.IsNil(dsId) {
			// first time
			if err = pc.setClientFromPromOption(dsId, po); err != nil {
				logger.Errorf("failed to setClientFromPromOption po:%s err:%v", po, err)
				continue
			}

			logger.Infof("setClientFromPromOption success, datasourceId: %d", dsId)
			PromOptions.Set(dsId, po)
			continue
		}

		localPo, has := PromOptions.Get(dsId)
		if !has || !localPo.Equal(po) {
			if err = pc.setClientFromPromOption(dsId, po); err != nil {
				logger.Errorf("failed to setClientFromPromOption: %v", err)
				// Evict the previous client so an updated datasource whose auth
				// or transport setup fails does not keep querying with old credentials.
				pc.Del(dsId)
				PromOptions.Del(dsId)
				continue
			}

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

	rt, err := dsauth.Wrap(newPromTransport(po, tlsConfig), po.Auth)
	if err != nil {
		return nil, err
	}

	return api.NewClient(api.Config{
		Address:      po.Url,
		RoundTripper: rt,
	})
}

func (pc *PromClientMap) newWriterClientFromPromOption(po PromOption) (api.Client, error) {
	tlsConfig, err := po.TLS.TLSConfig()
	if err != nil {
		return nil, fmt.Errorf("failed to create TLS config: %v", err)
	}

	rt, err := dsauth.Wrap(newPromTransport(po, tlsConfig), po.Auth)
	if err != nil {
		return nil, err
	}

	return api.NewClient(api.Config{
		Address:      po.WriteAddr,
		RoundTripper: rt,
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

	logger.Debugf("setClientFromPromOption: %d, %s", datasourceId, po)
	pc.Set(datasourceId, reader, w)

	return nil
}
