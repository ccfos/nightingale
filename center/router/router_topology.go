package router

import (
	"errors"
	"mime"
	"net/http"
	"strconv"

	"github.com/ccfos/nightingale/v6/archives"
	"github.com/ccfos/nightingale/v6/models"
	"github.com/ccfos/nightingale/v6/pkg/ginx"
	"github.com/ccfos/nightingale/v6/pkg/i18nx"
	"github.com/ccfos/nightingale/v6/pkg/topology"
	"github.com/gin-gonic/gin"
	"github.com/toolkits/pkg/logger"
	"gorm.io/gorm"
)

func (rt *Router) configTopologyRoutes(pages *gin.RouterGroup) {
	if rt.Topology == nil {
		return
	}
	group := pages.Group("/topology", rt.auth(), rt.user(), rt.perm(topology.PermissionView))
	group.GET("", rt.topologyList)
	group.GET("/:id", rt.topologyDetail)
	group.GET("/:id/versions/:version/original", rt.topologyFile(false))
	group.GET("/:id/versions/:version/preview", rt.topologyFile(true))

	manage := group.Group("", rt.perm(topology.PermissionManage))
	manage.POST("", rt.topologyUpload(false))
	manage.PUT("/:id", rt.topologyUpdate)
	manage.DELETE("/:id", rt.topologyDelete)
	manage.POST("/:id/versions", rt.topologyUpload(true))
	manage.POST("/:id/versions/:version/preview", rt.topologyAttachPreview)
	manage.POST("/:id/versions/:version/retry", rt.topologyRetry)
}

func topologyReply(c *gin.Context, data interface{}, err error) {
	if err == nil {
		ginx.NewRender(c).Data(data, nil)
		return
	}
	status, message := http.StatusInternalServerError, "Topology operation failed"
	var fileProblem *archives.Problem
	var tooLarge *http.MaxBytesError
	switch {
	case errors.As(err, &fileProblem) && fileProblem.Status < 500:
		status, message = fileProblem.Status, fileProblem.Message
	case errors.As(err, &tooLarge):
		status, message = http.StatusRequestEntityTooLarge, topology.ErrFile.Error()
	case errors.Is(err, topology.ErrMetadata), errors.Is(err, topology.ErrFile):
		status, message = http.StatusUnprocessableEntity, err.Error()
	case errors.Is(err, topology.ErrConflict), errors.Is(err, topology.ErrPreview):
		status, message = http.StatusConflict, err.Error()
	case errors.Is(err, gorm.ErrRecordNotFound):
		status, message = http.StatusNotFound, "Topology or version not found"
	default:
		logger.Errorf("topology operation: %v", err)
	}
	c.JSON(status, gin.H{"err": i18nx.Translate(c.GetHeader("X-Language"), message)})
}

func topologyID(c *gin.Context, param string) int64 {
	id, err := strconv.ParseInt(c.Param(param), 10, 64)
	if err != nil || id <= 0 {
		ginx.Bomb(http.StatusBadRequest, "Invalid topology identifier")
	}
	return id
}

func topologyUser(c *gin.Context) string {
	return c.MustGet("user").(*models.User).Username
}

func (rt *Router) topologyList(c *gin.Context) {
	page, _ := strconv.Atoi(c.Query("page"))
	limit, _ := strconv.Atoi(c.Query("limit"))
	list, total, err := rt.Topology.List(c.Request.Context(), topology.ListQuery{
		Keyword: c.Query("q"), Site: c.Query("site"), Category: c.Query("category"), Page: page, Limit: limit,
	})
	topologyReply(c, gin.H{"list": list, "total": total}, err)
}

func (rt *Router) topologyDetail(c *gin.Context) {
	page, _ := strconv.Atoi(c.Query("page"))
	detail, err := rt.Topology.Get(c.Request.Context(), topologyID(c, "id"), page)
	topologyReply(c, detail, err)
}

func topologyMultipart(c *gin.Context, files int64) (func(), error) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, files*topology.MaxFileBytes+(1<<20))
	if err := c.Request.ParseMultipartForm(2 << 20); err != nil {
		var limit *http.MaxBytesError
		if errors.As(err, &limit) {
			return nil, err
		}
		return nil, topology.ErrFile
	}
	return func() { _ = c.Request.MultipartForm.RemoveAll() }, nil
}

func topologyPart(c *gin.Context, key string) (topology.Upload, func(), error) {
	file, header, err := c.Request.FormFile(key)
	if err != nil {
		if errors.Is(err, http.ErrMissingFile) {
			return topology.Upload{}, nil, http.ErrMissingFile
		}
		return topology.Upload{}, nil, topology.ErrFile
	}
	return topology.Upload{Name: header.Filename, Body: file}, func() { _ = file.Close() }, nil
}

func (rt *Router) topologyUpload(existing bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		var id int64
		if existing {
			id = topologyID(c, "id")
		}
		cleanup, err := topologyMultipart(c, 2)
		if err != nil {
			topologyReply(c, nil, err)
			return
		}
		defer cleanup()
		metadata := topology.Metadata{
			Title: c.Request.PostForm.Get("title"), Site: c.Request.PostForm.Get("site"),
			Category: c.Request.PostForm.Get("category"), Description: c.Request.PostForm.Get("description"),
		}
		var revision int64
		if existing {
			revision, _ = strconv.ParseInt(c.Request.PostForm.Get("revision"), 10, 64)
			if revision < 1 {
				topologyReply(c, nil, topology.ErrConflict)
				return
			}
		}
		original, closeSource, err := topologyPart(c, "file")
		if err != nil {
			topologyReply(c, nil, topology.ErrFile)
			return
		}
		defer closeSource()
		var preview *topology.Upload
		supplied, closePreview, err := topologyPart(c, "preview")
		if err == nil {
			defer closePreview()
			preview = &supplied
		} else if !errors.Is(err, http.ErrMissingFile) {
			topologyReply(c, nil, err)
			return
		}

		version, err := rt.Topology.AddVersion(c.Request.Context(), id, revision, topologyUser(c), metadata, original, preview)
		topologyReply(c, version, err)
	}
}

func (rt *Router) topologyUpdate(c *gin.Context) {
	id := topologyID(c, "id")
	var input struct {
		topology.Metadata
		Revision int64 `json:"revision"`
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 16<<10)
	if c.ShouldBindJSON(&input) != nil || input.Revision < 1 {
		topologyReply(c, nil, topology.ErrMetadata)
		return
	}
	topologyReply(c, nil, rt.Topology.Update(c.Request.Context(), id, input.Revision, topologyUser(c), input.Metadata))
}

func (rt *Router) topologyDelete(c *gin.Context) {
	id := topologyID(c, "id")
	revision, _ := strconv.ParseInt(c.Query("revision"), 10, 64)
	if revision < 1 {
		topologyReply(c, nil, topology.ErrConflict)
		return
	}
	topologyReply(c, nil, rt.Topology.Delete(c.Request.Context(), id, revision, topologyUser(c)))
}

func (rt *Router) topologyAttachPreview(c *gin.Context) {
	id, version := topologyID(c, "id"), topologyID(c, "version")
	cleanup, err := topologyMultipart(c, 1)
	if err != nil {
		topologyReply(c, nil, err)
		return
	}
	defer cleanup()
	preview, closePreview, err := topologyPart(c, "preview")
	if err != nil {
		topologyReply(c, nil, topology.ErrFile)
		return
	}
	defer closePreview()
	topologyReply(c, nil, rt.Topology.SetPreview(c.Request.Context(), id, version, topologyUser(c), preview))
}

func (rt *Router) topologyRetry(c *gin.Context) {
	topologyReply(c, nil, rt.Topology.Retry(c.Request.Context(), topologyID(c, "id"), topologyID(c, "version")))
}

func (rt *Router) topologyFile(preview bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		version, err := rt.Topology.Version(c.Request.Context(), topologyID(c, "id"), topologyID(c, "version"))
		if err != nil {
			topologyReply(c, nil, err)
			return
		}
		file := version.Source
		disposition := "attachment"
		if preview {
			if version.Status != topology.Ready {
				topologyReply(c, nil, topology.ErrPreview)
				return
			}
			file, disposition = version.Preview, "inline"
		}
		handle, err := rt.Topology.Open(file)
		if err != nil {
			topologyReply(c, nil, err)
			return
		}
		defer handle.Close()
		stat, err := handle.Stat()
		if err != nil {
			topologyReply(c, nil, err)
			return
		}
		c.Header("Cache-Control", "private, no-store")
		c.Header("X-Content-Type-Options", "nosniff")
		c.Header("Content-Type", file.MIME)
		c.Header("Content-Disposition", mime.FormatMediaType(disposition, map[string]string{"filename": file.Name}))
		http.ServeContent(c.Writer, c.Request, file.Name, stat.ModTime(), handle)
	}
}
