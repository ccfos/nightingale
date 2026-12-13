package router

import (
	"net/http"
	"os"

	"github.com/ccfos/nightingale/v6/center/siteaccess"
	"github.com/ccfos/nightingale/v6/models"
	"github.com/ccfos/nightingale/v6/pkg/sitevpn"
	"github.com/gin-gonic/gin"
	"github.com/toolkits/pkg/ginx"
)

func siteVPNLocal(c *gin.Context) {
	if _, managed := siteaccess.ManagedIdentity(c.Request.Context()); managed || c.MustGet("user").(*models.User).IsDisabled() {
		ginx.Bomb(http.StatusForbidden, "forbidden")
	}
	c.Next()
}

func (rt *Router) siteVPNSocket() string {
	if path := rt.Center.SiteVPNSocket; path != "" {
		return path
	}
	return os.Getenv(sitevpn.SocketEnv)
}

func (rt *Router) siteVPNStatus(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	socket := rt.siteVPNSocket()
	if socket == "" {
		ginx.NewRender(c).Data(sitevpn.Status{}, nil)
		return
	}
	status, err := sitevpn.Call(c.Request.Context(), socket, nil)
	if err != nil {
		status = sitevpn.Status{Configured: true, Enabled: true, State: "unavailable", Problem: "connector_unavailable"}
	}
	status.Configured = true
	ginx.NewRender(c).Data(status, nil)
}

func (rt *Router) siteVPNPair(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	socket := rt.siteVPNSocket()
	if socket == "" {
		ginx.NewRender(c).Message("connector_unavailable")
		return
	}
	var input sitevpn.PairRequest
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, sitevpn.MaxPairBody)
	if err := c.ShouldBindJSON(&input); err != nil || !sitevpn.ValidEnrollmentCode(input.Code) {
		ginx.NewRender(c).Message("invalid_code")
		return
	}
	status, err := sitevpn.Call(c.Request.Context(), socket, &input)
	ginx.NewRender(c).Data(status, err)
}

func (rt *Router) siteVPNTest(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	socket := rt.siteVPNSocket()
	if socket == "" {
		ginx.NewRender(c).Message("connector_unavailable")
		return
	}
	status, err := sitevpn.Test(c.Request.Context(), socket)
	ginx.NewRender(c).Data(status, err)
}

func (rt *Router) siteVPNDelete(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	socket := rt.siteVPNSocket()
	if socket == "" {
		ginx.NewRender(c).Message("connector_unavailable")
		return
	}
	status, err := sitevpn.Delete(c.Request.Context(), socket)
	ginx.NewRender(c).Data(status, err)
}

func (rt *Router) siteVPNEnable(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	socket := rt.siteVPNSocket()
	if socket == "" {
		ginx.NewRender(c).Message("connector_unavailable")
		return
	}
	var input sitevpn.EnableRequest
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 128)
	if c.ShouldBindJSON(&input) != nil || input.Enabled == nil {
		ginx.NewRender(c).Message("invalid_request")
		return
	}
	status, err := sitevpn.SetEnabled(c.Request.Context(), socket, *input.Enabled)
	ginx.NewRender(c).Data(status, err)
}
