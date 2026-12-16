package prom

import (
	"sync"

	"github.com/ccfos/nightingale/v6/pkg/ctx"
	"github.com/ccfos/nightingale/v6/pkg/prom"
)

type PromClientMap struct {
	// syncMu serializes loadFromDatabase across the background polling loop and
	// on-demand SyncOnce calls triggered by datasource mutations or pub/sub.
	syncMu sync.Mutex

	sync.RWMutex
	ctx           *ctx.Context
	engineName    string
	ReaderClients map[int64]prom.API
	WriterClients map[int64]prom.WriterType
	// options tracks the effective PromOption applied to this PromClientMap so
	// multiple instances in the same process do not clobber change detection via
	// the package-level PromOptions singleton.
	options map[int64]PromOption
}

func (pc *PromClientMap) Set(datasourceId int64, r prom.API, w prom.WriterType) {
	if r == nil {
		return
	}
	pc.Lock()
	defer pc.Unlock()
	if pc.ReaderClients == nil {
		pc.ReaderClients = make(map[int64]prom.API)
	}
	if pc.WriterClients == nil {
		pc.WriterClients = make(map[int64]prom.WriterType)
	}
	pc.ReaderClients[datasourceId] = r
	pc.WriterClients[datasourceId] = w
}

func (pc *PromClientMap) GetDatasourceIds() []int64 {
	pc.RLock()
	defer pc.RUnlock()
	var datasourceIds []int64
	for k := range pc.ReaderClients {
		datasourceIds = append(datasourceIds, k)
	}

	return datasourceIds
}

func (pc *PromClientMap) GetCli(datasourceId int64) prom.API {
	pc.RLock()
	defer pc.RUnlock()
	c := pc.ReaderClients[datasourceId]
	return c
}

func (pc *PromClientMap) GetWriterCli(datasourceId int64) prom.WriterType {
	pc.RLock()
	defer pc.RUnlock()
	c := pc.WriterClients[datasourceId]
	return c
}

func (pc *PromClientMap) IsNil(datasourceId int64) bool {
	pc.RLock()
	defer pc.RUnlock()

	c, exists := pc.ReaderClients[datasourceId]
	if !exists {
		return true
	}

	return c == nil
}

func (pc *PromClientMap) Reset() {
	pc.Lock()
	defer pc.Unlock()

	pc.ReaderClients = make(map[int64]prom.API)
	pc.WriterClients = make(map[int64]prom.WriterType)
	pc.options = make(map[int64]PromOption)
}

func (pc *PromClientMap) Del(datasourceId int64) {
	pc.Lock()
	defer pc.Unlock()
	delete(pc.ReaderClients, datasourceId)
	delete(pc.WriterClients, datasourceId)
	delete(pc.options, datasourceId)
}

func (pc *PromClientMap) getOption(datasourceId int64) (PromOption, bool) {
	pc.RLock()
	defer pc.RUnlock()
	if pc.options == nil {
		return PromOption{}, false
	}
	po, ok := pc.options[datasourceId]
	return po, ok
}

func (pc *PromClientMap) setOption(datasourceId int64, po PromOption) {
	pc.Lock()
	if pc.options == nil {
		pc.options = make(map[int64]PromOption)
	}
	pc.options[datasourceId] = po
	pc.Unlock()
}
