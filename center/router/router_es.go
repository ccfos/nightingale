package router

import (
	"strings"

	"github.com/ccfos/nightingale/v6/datasource"
	"github.com/ccfos/nightingale/v6/datasource/es"
	"github.com/ccfos/nightingale/v6/datasource/opensearch"
	"github.com/ccfos/nightingale/v6/dscache"
	"github.com/ccfos/nightingale/v6/pkg/ginx"
	"github.com/ccfos/nightingale/v6/pkg/logx"

	"github.com/gin-gonic/gin"
)

type esIndicesQuerier interface {
	QueryIndices() ([]string, error)
}

type esFieldsQuerier interface {
	QueryFields(indexes []string) ([]string, error)
}

type esFieldValueQuerier interface {
	QueryFieldValue(indexes []string, field string, query string) ([]string, error)
}

type esVersionProvider interface {
	ESVersion() string
}

type datasourceUnwrapper interface {
	Unwrap() datasource.Datasource
}

const maxDatasourceUnwrapDepth = 8

func normalizeESLookupCate(cate string) string {
	return strings.TrimSuffix(strings.TrimSpace(cate), ".logging")
}

func lookupESDatasource(c *gin.Context, cate string, dsID int64) datasource.Datasource {
	lookupCate := normalizeESLookupCate(cate)
	if lookupCate != es.ESType {
		logx.Warningf(c.Request.Context(), "invalid es cate:%q cluster:%d", cate, dsID)
		ginx.Bomb(200, "cluster not exists")
	}
	plug, exists := dscache.DsCache.Get(lookupCate, dsID)
	if !exists {
		logx.Warningf(c.Request.Context(), "cluster:%d not exists", dsID)
		ginx.Bomb(200, "cluster not exists")
	}
	return plug
}

// resolveESCapability resolves a capability interface or concrete ES client across wrapped datasources.
func resolveESCapability[T any](plug datasource.Datasource) (T, bool) {
	var zero T
	cur := plug
	for i := 0; i < maxDatasourceUnwrapDepth && cur != nil; i++ {
		if _, isOS := cur.(*opensearch.OpenSearch); isOS {
			return zero, false
		}
		if matched, ok := cur.(T); ok {
			return matched, true
		}
		u, ok := cur.(datasourceUnwrapper)
		if !ok {
			break
		}
		cur = u.Unwrap()
	}
	return zero, false
}

type IndexReq struct {
	Cate         string `json:"cate"`
	DatasourceId int64  `json:"datasource_id"`
	Index        string `json:"index"`
}

type FieldValueReq struct {
	Cate         string   `json:"cate"`
	DatasourceId int64    `json:"datasource_id"`
	Index        string   `json:"index"`
	Query        FieldObj `json:"query"`
}

type FieldObj struct {
	Find  string `json:"find"`
	Field string `json:"field"`
	Query string `json:"query"`
}

func (rt *Router) QueryIndices(c *gin.Context) {
	var f IndexReq
	ginx.BindJSON(c, &f)

	plug := lookupESDatasource(c, f.Cate, f.DatasourceId)

	querier, ok := resolveESCapability[esIndicesQuerier](plug)
	if !ok {
		ginx.Bomb(200, "cluster not elasticsearch")
	}

	indices, err := querier.QueryIndices()
	ginx.Dangerous(err)

	ginx.NewRender(c).Data(indices, nil)
}

func (rt *Router) QueryFields(c *gin.Context) {
	var f IndexReq
	ginx.BindJSON(c, &f)

	plug := lookupESDatasource(c, f.Cate, f.DatasourceId)

	querier, ok := resolveESCapability[esFieldsQuerier](plug)
	if !ok {
		ginx.Bomb(200, "cluster not elasticsearch")
	}

	fields, err := querier.QueryFields([]string{f.Index})
	ginx.Dangerous(err)

	ginx.NewRender(c).Data(fields, nil)
}

func (rt *Router) QueryESVariable(c *gin.Context) {
	var f FieldValueReq
	ginx.BindJSON(c, &f)

	plug := lookupESDatasource(c, f.Cate, f.DatasourceId)

	querier, ok := resolveESCapability[esFieldValueQuerier](plug)
	if !ok {
		ginx.Bomb(200, "cluster not elasticsearch")
	}

	fields, err := querier.QueryFieldValue([]string{f.Index}, f.Query.Field, f.Query.Query)
	ginx.Dangerous(err)

	ginx.NewRender(c).Data(fields, nil)
}

// ESClusterInfo returns ES cluster metadata (version, SQL support status).
func (rt *Router) ESClusterInfo(c *gin.Context) {
	var f struct {
		Cate         string `json:"cate"`
		DatasourceId int64  `json:"datasource_id"`
	}
	ginx.BindJSON(c, &f)

	plug := lookupESDatasource(c, f.Cate, f.DatasourceId)

	var version string
	if provider, ok := resolveESCapability[esVersionProvider](plug); ok {
		version = provider.ESVersion()
	} else if escli, ok := resolveESCapability[*es.Elasticsearch](plug); ok {
		version = escli.Version
	} else {
		ginx.Bomb(200, "cluster not elasticsearch")
	}

	ginx.NewRender(c).Data(gin.H{
		"version":          version,
		"is_sql_supported": es.IsESSQLSupported(version),
	}, nil)
}
