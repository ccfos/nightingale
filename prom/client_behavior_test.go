package prom

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/ccfos/nightingale/v6/models"
	n9ectx "github.com/ccfos/nightingale/v6/pkg/ctx"
	promkit "github.com/ccfos/nightingale/v6/pkg/prom"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestPromClientMap_SelectsReaderAndWriterByDatasource(t *testing.T) {
	pc := &PromClientMap{}
	pc.Reset()
	require.NoError(t, pc.setClientFromPromOption(11, PromOption{
		Url: "http://127.0.0.1:19090/read", WriteAddr: "http://127.0.0.1:19091/write",
	}))
	reader, writer := pc.GetCli(11), pc.GetWriterCli(11)

	pc.Set(22, reader, writer)

	require.Same(t, reader, pc.GetCli(22))
	require.Equal(t, writer, pc.GetWriterCli(22))
	require.False(t, pc.IsNil(11))
	require.ElementsMatch(t, []int64{11, 22}, pc.GetDatasourceIds())
	require.Nil(t, pc.GetCli(99))
	require.Equal(t, promkit.WriterType{}, pc.GetWriterCli(99))
	require.True(t, pc.IsNil(99))
}

func TestPromClientMap_NilReaderDoesNotReplaceClients(t *testing.T) {
	pc := &PromClientMap{}
	pc.Reset()
	require.NoError(t, pc.setClientFromPromOption(1, PromOption{Url: "http://127.0.0.1:19090"}))
	reader, writer := pc.GetCli(1), pc.GetWriterCli(1)

	pc.Set(1, nil, promkit.WriterType{})
	pc.Set(2, nil, writer)

	require.Same(t, reader, pc.GetCli(1))
	require.Equal(t, writer, pc.GetWriterCli(1))
	require.True(t, pc.IsNil(2))
	require.Equal(t, promkit.WriterType{}, pc.GetWriterCli(2))
	pc.ReaderClients[3] = nil
	require.True(t, pc.IsNil(3))
}

func TestPromClientMap_DeleteRemovesBothClients(t *testing.T) {
	pc := &PromClientMap{}
	pc.Reset()
	require.NoError(t, pc.setClientFromPromOption(1, PromOption{Url: "http://127.0.0.1:19090"}))

	pc.Del(1)

	require.True(t, pc.IsNil(1))
	require.Equal(t, promkit.WriterType{}, pc.GetWriterCli(1))
	require.Empty(t, pc.GetDatasourceIds())
}

func TestPromClientMap_ResetClearsBothMaps(t *testing.T) {
	pc := &PromClientMap{}
	pc.Reset()
	require.NoError(t, pc.setClientFromPromOption(1, PromOption{Url: "http://127.0.0.1:19090"}))

	pc.Reset()

	require.Empty(t, pc.ReaderClients)
	require.Empty(t, pc.WriterClients)
	pc.Set(2, nil, promkit.WriterType{})
	require.Empty(t, pc.GetDatasourceIds())
}

func TestSetClientFromPromOption_RejectsInvalidConfiguration(t *testing.T) {
	tests := []struct {
		name   string
		id     int64
		option PromOption
		want   string
	}{
		{name: "negative id", id: -1, want: "clusterName"},
		{name: "missing URL", id: 1, want: "url is blank"},
		{name: "invalid reader URL", id: 1, option: PromOption{Url: "://bad"}, want: "newClientFromPromOption"},
		{
			name: "invalid writer URL", id: 1,
			option: PromOption{Url: "http://127.0.0.1:19090", WriteAddr: "://bad"},
			want:   "newClientFromPromOption",
		},
		{
			name: "invalid TLS CA", id: 1,
			option: PromOption{Url: "http://127.0.0.1:19090", TLS: models.TLS{CACert: "invalid PEM"}},
			want:   "TLS config",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pc := &PromClientMap{ReaderClients: map[int64]promkit.API{}, WriterClients: map[int64]promkit.WriterType{}}

			err := pc.setClientFromPromOption(tt.id, tt.option)

			require.ErrorContains(t, err, tt.want)
			require.Empty(t, pc.ReaderClients)
			require.Empty(t, pc.WriterClients)
		})
	}
}

func TestPromClients_KeepSeparateReadAndWriteAddresses(t *testing.T) {
	pc := &PromClientMap{}
	option := PromOption{Url: "http://127.0.0.1:19090/read", WriteAddr: "http://127.0.0.1:19091/write"}

	reader, err := pc.newReaderClientFromPromOption(option)
	require.NoError(t, err)
	writer, err := pc.newWriterClientFromPromOption(option)
	require.NoError(t, err)

	require.Equal(t, "http://127.0.0.1:19090/read/api/v1/query", reader.URL("/api/v1/query", nil).String())
	require.Equal(t, "http://127.0.0.1:19091/write/api/v1/write", writer.URL("/api/v1/write", nil).String())
}

func TestPromOption_EqualDetectsConnectionChanges(t *testing.T) {
	tests := []struct {
		name   string
		change func(*PromOption)
	}{
		{name: "read address", change: func(p *PromOption) { p.Url = "changed" }},
		{name: "use custom reader", change: func(p *PromOption) { p.ReaderCustom = &ReaderClientCustomization{} }},
		{name: "write address", change: func(p *PromOption) { p.WriteAddr = "changed" }},
		{name: "username", change: func(p *PromOption) { p.BasicAuthUser = "changed" }},
		{name: "password", change: func(p *PromOption) { p.BasicAuthPass = "changed" }},
		{name: "timeout", change: func(p *PromOption) { p.Timeout++ }},
		{name: "dial timeout", change: func(p *PromOption) { p.DialTimeout++ }},
		{name: "idle connections", change: func(p *PromOption) { p.MaxIdleConnsPerHost++ }},
		{name: "header count", change: func(p *PromOption) { p.Headers = nil }},
		{name: "header value", change: func(p *PromOption) { p.Headers = []string{"X-Tenant", "other"} }},
		{name: "skip TLS verification", change: func(p *PromOption) { p.TLS.SkipTlsVerify = true }},
		{name: "CA", change: func(p *PromOption) { p.TLS.CACert = "ca" }},
		{name: "client cert", change: func(p *PromOption) { p.TLS.ClientCert = "cert" }},
		{name: "client key", change: func(p *PromOption) { p.TLS.ClientKey = "key" }},
		{name: "server name", change: func(p *PromOption) { p.TLS.ServerName = "server" }},
		{name: "minimum TLS", change: func(p *PromOption) { p.TLS.MinVersion = "1.2" }},
		{name: "maximum TLS", change: func(p *PromOption) { p.TLS.MaxVersion = "1.3" }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			base := PromOption{Url: "http://127.0.0.1:19090", Headers: []string{"X-Tenant", "team"}}
			changed := base
			tt.change(&changed)

			require.False(t, base.Equal(changed))
			require.True(t, base.Equal(base))
		})
	}

	customBase := PromOption{
		Url:          "http://127.0.0.1:19090",
		ReaderCustom: &ReaderClientCustomization{CacheKey: "edge:1:c1"},
	}
	require.True(t, customBase.Equal(PromOption{
		Url:          "http://127.0.0.1:19090",
		ReaderCustom: &ReaderClientCustomization{CacheKey: "edge:1:c1"},
	}))
	require.False(t, customBase.Equal(PromOption{
		Url:          "http://127.0.0.1:19090",
		ReaderCustom: &ReaderClientCustomization{CacheKey: "edge:1:c2"},
	}))
}

func TestPromOptions_SetGetAndDelete(t *testing.T) {
	options := &PromOptionsStruct{Data: make(map[int64]PromOption)}
	original := PromOption{Url: "http://127.0.0.1:19090"}
	options.Set(1, original)

	got, found := options.Get(1)

	require.True(t, found)
	require.Equal(t, original, got)
	options.Set(1, PromOption{Url: "http://127.0.0.1:19091"})
	got, found = options.Get(1)
	require.True(t, found)
	require.Equal(t, "http://127.0.0.1:19091", got.Url)
	options.Del(1)
	_, found = options.Get(1)
	require.False(t, found)
}

func TestPromClientMap_LoadFromEmptyDatabaseRemovesStaleClients(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })
	require.NoError(t, db.AutoMigrate(&models.Datasource{}))
	pc := &PromClientMap{ctx: n9ectx.NewContext(context.Background(), db, true)}
	pc.Reset()
	require.NoError(t, pc.setClientFromPromOption(42, PromOption{Url: "http://127.0.0.1:19090"}))
	original := PromOptions
	PromOptions = &PromOptionsStruct{Data: map[int64]PromOption{42: {Url: "http://127.0.0.1:19090"}}}
	t.Cleanup(func() { PromOptions = original })

	pc.loadFromDatabase()

	require.Empty(t, pc.GetDatasourceIds())
	require.Equal(t, promkit.WriterType{}, pc.GetWriterCli(42))
	_, found := PromOptions.Get(42)
	require.False(t, found)
}

func TestNewPromTransport_RetiresIdleConnectionsBeforeServer(t *testing.T) {
	transport := newPromTransport(PromOption{Timeout: 5000, DialTimeout: 1000, MaxIdleConnsPerHost: 8}, nil)

	require.Equal(t, 30*time.Second, transport.IdleConnTimeout)
	require.Less(t, transport.IdleConnTimeout, time.Minute, "must stay below VictoriaMetrics' default -http.idleConnTimeout")
	require.Equal(t, 5*time.Second, transport.ResponseHeaderTimeout)
	require.Equal(t, 8, transport.MaxIdleConnsPerHost)
}

func TestExtractPromSettingsDeterminism(t *testing.T) {
	settings := map[string]interface{}{
		"internal_addr":            " http://10.0.0.1:9090 ",
		"prometheus.internal_addr": "http://10.0.0.2:9090",
		"write_addr":               " http://10.0.0.3:9090 ",
		"prometheus.write_addr":    "http://10.0.0.4:9090",
	}
	require.Equal(t, "http://10.0.0.1:9090", extractPromInternalAddr(settings))
	require.Equal(t, "http://10.0.0.3:9090", extractPromWriteAddr(settings))

	// Fallback to prometheus.* when bare keys are absent or non-string without panicking.
	require.Equal(t, "http://10.0.0.2:9090", extractPromInternalAddr(map[string]interface{}{
		"internal_addr":            12345,
		"prometheus.internal_addr": " http://10.0.0.2:9090 ",
	}))
	require.Equal(t, "http://10.0.0.4:9090", extractPromWriteAddr(map[string]interface{}{
		"write_addr":            nil,
		"prometheus.write_addr": " http://10.0.0.4:9090 ",
	}))
}

type roundTripperFunc func(*http.Request) (*http.Response, error)

func (f roundTripperFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestPromClientMap_CenterReaderClientHook(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })
	require.NoError(t, db.AutoMigrate(&models.Datasource{}))

	directCalls := 0
	directSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		directCalls++
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"success","data":{"resultType":"vector","result":[]}}`))
	}))
	t.Cleanup(directSrv.Close)

	ds := models.Datasource{
		Name:        "custom-prom",
		PluginType:  models.PROMETHEUS,
		Category:    "timeseries",
		ClusterName: "cluster-a",
		HTTPJson:    models.HTTP{Url: ""}, // only internal_addr set
		SettingsJson: map[string]interface{}{
			"custom_reader": true,
			"internal_addr": "http://10.10.1.2:9090",
			"write_addr":    "http://10.10.1.3:9090/write",
		},
	}
	require.NoError(t, ds.Add(n9ectx.NewContext(context.Background(), db, true)))

	pc := &PromClientMap{
		ctx:           n9ectx.NewContext(context.Background(), db, true),
		ReaderClients: map[int64]promkit.API{},
		WriterClients: map[int64]promkit.WriterType{},
	}
	origPromOptions := PromOptions
	PromOptions = &PromOptionsStruct{Data: make(map[int64]PromOption)}
	t.Cleanup(func() { PromOptions = origPromOptions })

	origHook := CenterReaderClientHook
	t.Cleanup(func() { CenterReaderClientHook = origHook })

	var hookedKeys []string
	var lastRoundTripCluster string
	CenterReaderClientHook = func(d *models.Datasource, po PromOption) (*ReaderClientCustomization, bool) {
		if b, _ := d.SettingsJson["custom_reader"].(bool); !b {
			return nil, false
		}
		key := d.ClusterName + "|" + extractPromInternalAddr(d.SettingsJson)
		hookedKeys = append(hookedKeys, key)
		return &ReaderClientCustomization{
			Address: "http://custom-prom.invalid",
			RoundTripper: roundTripperFunc(func(req *http.Request) (*http.Response, error) {
				lastRoundTripCluster = d.ClusterName
				rec := httptest.NewRecorder()
				rec.Header().Set("Content-Type", "application/json")
				_, _ = rec.WriteString(`{"status":"success","data":{"resultType":"vector","result":[]}}`)
				return rec.Result(), nil
			}),
			CacheKey: key,
		}, true
	}

	pc.loadFromDatabase()
	require.False(t, pc.IsNil(ds.Id))
	require.Equal(t, []string{"cluster-a|http://10.10.1.2:9090"}, hookedKeys)
	require.Equal(t, "http://10.10.1.3:9090/write", pc.GetWriterCli(ds.Id).Opts.Url)
	require.Equal(t, "http://10.10.1.3:9090/write/api/v1/write", pc.GetWriterCli(ds.Id).Client.URL("/api/v1/write", nil).String())

	_, _, err = pc.GetCli(ds.Id).Query(context.Background(), "up", time.Now())
	require.NoError(t, err)
	require.Equal(t, "cluster-a", lastRoundTripCluster)
	require.Equal(t, 0, directCalls)

	// Changing cluster_name refreshes reader client via ReaderCustom.CacheKey.
	ds.ClusterName = "cluster-b"
	require.NoError(t, ds.Update(n9ectx.NewContext(context.Background(), db, true), "cluster_name"))
	pc.loadFromDatabase()
	_, _, err = pc.GetCli(ds.Id).Query(context.Background(), "up", time.Now())
	require.NoError(t, err)
	require.Equal(t, "cluster-b", lastRoundTripCluster)

	// Disabling custom_reader switches back to direct reader client.
	ds.HTTPJson.Url = directSrv.URL
	ds.SettingsJson["custom_reader"] = false
	require.NoError(t, ds.Update(n9ectx.NewContext(context.Background(), db, true), "http", "settings"))
	pc.loadFromDatabase()
	_, _, err = pc.GetCli(ds.Id).Query(context.Background(), "up", time.Now())
	require.NoError(t, err)
	require.Equal(t, 1, directCalls)
}

func TestPromClientMap_CenterReaderClientHookZeroCacheKeyTransitions(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })
	require.NoError(t, db.AutoMigrate(&models.Datasource{}))

	directCalls := 0
	directSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		directCalls++
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"success","data":{"resultType":"vector","result":[]}}`))
	}))
	t.Cleanup(directSrv.Close)

	ds := models.Datasource{
		Name:       "zero-key-prom",
		PluginType: models.PROMETHEUS,
		Category:   "timeseries",
		HTTPJson:   models.HTTP{Url: directSrv.URL},
	}
	require.NoError(t, ds.Add(n9ectx.NewContext(context.Background(), db, true)))

	pc := &PromClientMap{
		ctx:           n9ectx.NewContext(context.Background(), db, true),
		ReaderClients: map[int64]promkit.API{},
		WriterClients: map[int64]promkit.WriterType{},
	}
	origPromOptions := PromOptions
	PromOptions = &PromOptionsStruct{Data: make(map[int64]PromOption)}
	t.Cleanup(func() { PromOptions = origPromOptions })

	origHook := CenterReaderClientHook
	t.Cleanup(func() { CenterReaderClientHook = origHook })

	useCustom := false
	customCalls := 0
	CenterReaderClientHook = func(d *models.Datasource, po PromOption) (*ReaderClientCustomization, bool) {
		if !useCustom {
			return nil, false
		}
		return &ReaderClientCustomization{
			Address: po.Url,
			RoundTripper: roundTripperFunc(func(req *http.Request) (*http.Response, error) {
				customCalls++
				rec := httptest.NewRecorder()
				rec.Header().Set("Content-Type", "application/json")
				_, _ = rec.WriteString(`{"status":"success","data":{"resultType":"vector","result":[]}}`)
				return rec.Result(), nil
			}),
			CacheKey: "", // zero-value CacheKey must still trigger transition
		}, true
	}

	// 1. Direct
	pc.loadFromDatabase()
	_, _, err = pc.GetCli(ds.Id).Query(context.Background(), "up", time.Now())
	require.NoError(t, err)
	require.Equal(t, 1, directCalls)
	require.Equal(t, 0, customCalls)

	// 2. Direct -> Custom (empty CacheKey, ordinary options unchanged)
	useCustom = true
	pc.loadFromDatabase()
	_, _, err = pc.GetCli(ds.Id).Query(context.Background(), "up", time.Now())
	require.NoError(t, err)
	require.Equal(t, 1, directCalls)
	require.Equal(t, 1, customCalls)

	// 3. Custom -> Direct (ordinary options still unchanged)
	useCustom = false
	pc.loadFromDatabase()
	_, _, err = pc.GetCli(ds.Id).Query(context.Background(), "up", time.Now())
	require.NoError(t, err)
	require.Equal(t, 2, directCalls)
	require.Equal(t, 1, customCalls)
}

func TestPromClientMap_CenterReaderClientHookReusedStructMutatedInPlace(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })
	require.NoError(t, db.AutoMigrate(&models.Datasource{}))

	ds := models.Datasource{
		Name:        "reused-hook-prom",
		PluginType:  models.PROMETHEUS,
		Category:    "timeseries",
		ClusterName: "cluster-a",
		HTTPJson:    models.HTTP{Url: "http://127.0.0.1:19090"},
	}
	require.NoError(t, ds.Add(n9ectx.NewContext(context.Background(), db, true)))

	pc := &PromClientMap{
		ctx:           n9ectx.NewContext(context.Background(), db, true),
		ReaderClients: map[int64]promkit.API{},
		WriterClients: map[int64]promkit.WriterType{},
	}
	origPromOptions := PromOptions
	PromOptions = &PromOptionsStruct{Data: make(map[int64]PromOption)}
	t.Cleanup(func() { PromOptions = origPromOptions })

	origHook := CenterReaderClientHook
	t.Cleanup(func() { CenterReaderClientHook = origHook })

	var lastCluster string
	shared := &ReaderClientCustomization{Address: "http://custom-prom.invalid"}
	CenterReaderClientHook = func(d *models.Datasource, po PromOption) (*ReaderClientCustomization, bool) {
		cluster := d.ClusterName
		shared.CacheKey = cluster
		shared.RoundTripper = roundTripperFunc(func(req *http.Request) (*http.Response, error) {
			lastCluster = cluster
			rec := httptest.NewRecorder()
			rec.Header().Set("Content-Type", "application/json")
			_, _ = rec.WriteString(`{"status":"success","data":{"resultType":"vector","result":[]}}`)
			return rec.Result(), nil
		})
		return shared, true
	}

	pc.loadFromDatabase()
	_, _, err = pc.GetCli(ds.Id).Query(context.Background(), "up", time.Now())
	require.NoError(t, err)
	require.Equal(t, "cluster-a", lastCluster)

	ds.ClusterName = "cluster-b"
	require.NoError(t, ds.Update(n9ectx.NewContext(context.Background(), db, true), "cluster_name"))
	pc.loadFromDatabase()
	_, _, err = pc.GetCli(ds.Id).Query(context.Background(), "up", time.Now())
	require.NoError(t, err)
	require.Equal(t, "cluster-b", lastCluster)
}
