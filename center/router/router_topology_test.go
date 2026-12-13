package router

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/ccfos/nightingale/v6/models"
	"github.com/ccfos/nightingale/v6/pkg/topology"
	"github.com/stretchr/testify/require"
)

func TestTopologyRoutesProtectAllFileVersions(t *testing.T) {
	r, rt, reader := archiveTestRouter(t)
	db := rt.Ctx.DB
	require.NoError(t, db.AutoMigrate(&models.TopologyDiagram{}, &models.TopologyVersion{}, &models.RoleOperation{}))
	rt.Topology = topology.New(db, t.TempDir(), "", "")
	routes := r.Group("/api/n9e")
	rt.configTopologyRoutes(routes)
	require.NoError(t, db.Create(&models.RoleOperation{RoleName: "Guest", Operation: topology.PermissionView}).Error)
	require.NoError(t, db.Create(&models.RoleOperation{RoleName: "Operator", Operation: "/targets"}).Error)
	operator := &models.User{Username: "topology-device-operator", Roles: "Operator"}
	require.NoError(t, db.Create(operator).Error)

	var data bytes.Buffer
	require.NoError(t, png.Encode(&data, image.NewRGBA(image.Rect(0, 0, 8, 8))))
	ctx := context.Background()
	v, err := rt.Topology.AddVersion(ctx, 0, 0, "root", topology.Metadata{Title: "Network", Category: "network"}, topology.Upload{Name: "网络图.png", Body: bytes.NewReader(data.Bytes())}, nil)
	require.NoError(t, err)
	url := fmt.Sprintf("/api/n9e/topology/%d/versions/%d", v.DiagramID, v.ID)
	for _, kind := range []string{"/original", "/preview"} {
		w := archiveRequest(r, "GET", url+kind, nil, "")
		require.Equal(t, http.StatusUnauthorized, w.Code)
		w = archiveRequest(r, "GET", url+kind, nil, operator.Username)
		require.Equal(t, http.StatusForbidden, w.Code)
		req := httptest.NewRequest("GET", url+kind, nil)
		req.Header.Set("X-Archive-Test-User", reader.Username)
		req.Header.Set("Range", "bytes=0-7")
		w = httptest.NewRecorder()
		r.ServeHTTP(w, req)
		require.Equal(t, http.StatusPartialContent, w.Code, w.Body.String())
		require.Equal(t, data.Bytes()[:8], w.Body.Bytes())
		require.Equal(t, "private, no-store", w.Header().Get("Cache-Control"))
	}
	w := archiveRequest(r, "POST", url+"/retry", nil, reader.Username)
	require.Equal(t, http.StatusForbidden, w.Code)
	w = archiveRequest(r, "GET", fmt.Sprintf("/api/n9e/topology/%d/versions/%d/preview", v.DiagramID+1, v.ID), nil, reader.Username)
	require.Equal(t, http.StatusNotFound, w.Code)
}
