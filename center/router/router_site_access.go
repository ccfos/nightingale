package router

import (
	"net/http"
	"slices"
	"strconv"

	"github.com/ccfos/nightingale/v6/center/siteaccess"
	"github.com/ccfos/nightingale/v6/models"
	"github.com/ccfos/nightingale/v6/pkg/ginx"
	"github.com/gin-gonic/gin"
	"github.com/toolkits/pkg/logger"
)

func (rt *Router) configSiteAccess() {
	if rt.SiteAccess != nil || !rt.Center.SiteAccess.Enable || rt.Ctx == nil || !rt.Ctx.IsCenter {
		return
	}
	access, err := siteaccess.New(rt.Center.SiteAccess, rt.Ctx.DB, rt.Redis)
	if err != nil {
		logger.Errorf("site access unavailable: %v", err)
		return
	}
	if err := access.Serve(rt.Ctx.Ctx, rt.Center.UseFileAssets); err != nil {
		logger.Errorf("site access ingress unavailable: %v", err)
		return
	}
	rt.SiteAccess = access
	access.Start(rt.Ctx.Ctx)
}

const (
	managedLANClaim      = "site_lan_oidc"
	managedLANSessionKey = "siteLANSession"
	lanVersionClaim      = "site_lan_version"
	lanVersionKey        = "siteLANVersion"
	lanReadonlyKey       = "siteLANReadonly"
)

func safeLANRead(method, path string) bool {
	if method != http.MethodGet {
		return false
	}
	switch path {
	case "/api/n9e/site-access/health", "/api/n9e/self/profile", "/api/n9e/self/perms",
		"/api/n9e/busi-groups", "/api/n9e/targets", "/api/n9e/alert-cur-events/list":
		return true
	default:
		return false
	}
}

// Legacy managed tokens were issued before the first credential reset (version zero).
func lanSessionVersion(claims map[string]any) (uint64, error) {
	raw, exists := claims[lanVersionClaim]
	if !exists {
		return 0, nil
	}
	value, _ := raw.(string)
	return strconv.ParseUint(value, 10, 64)
}

func (rt *Router) siteLANAccess(c *gin.Context, id int64, managedSession bool, sessionVersion uint64, tryReadonly bool) (bool, bool) {
	if !rt.Center.SiteAccess.Enable {
		return !managedSession, false
	}
	if rt.SiteAccess == nil {
		return !managedSession && rt.unmanagedSiteUser(c, id), false
	}
	return rt.SiteAccess.LANAccess(c.Request.Context(), id, managedSession, sessionVersion, tryReadonly)
}

func (rt *Router) unmanagedSiteUser(c *gin.Context, id int64) bool {
	return !rt.Center.SiteAccess.Enable ||
		siteaccess.UnmanagedLocal(c.Request.Context(), rt.Ctx.DB, id, rt.Center.SiteAccess.LANEmergencyUsers)
}

func (rt *Router) lanReadonlyGroups(c *gin.Context, operation string, requested []int64) []int64 {
	user := c.MustGet("user").(*models.User)
	permitted, err := user.CheckPerm(rt.Ctx, operation)
	ginx.Dangerous(err)
	if !permitted {
		ginx.Bomb(http.StatusForbidden, "forbidden")
	}
	groups, err := models.MyBusiGroupIds(rt.Ctx, user.Id)
	ginx.Dangerous(err)
	groups = slices.DeleteFunc(groups, func(id int64) bool { return id <= 0 })
	if len(requested) == 0 {
		return groups
	}
	for _, id := range requested {
		if !slices.Contains(groups, id) {
			ginx.Bomb(http.StatusForbidden, "forbidden")
		}
	}
	return requested
}

func managedWeb(c *gin.Context) bool {
	_, ok := siteaccess.ManagedIdentity(c.Request.Context())
	return ok
}

func checkManagedWebGroup(c *gin.Context, gid int64) {
	if identity, ok := siteaccess.ManagedIdentity(c.Request.Context()); ok && (gid <= 0 || !slices.Contains(identity.Groups, gid)) {
		ginx.Bomb(http.StatusForbidden, "forbidden")
	}
}

func (rt *Router) managedWebGroups(c *gin.Context, op string, requested []int64) []int64 {
	identity, _ := siteaccess.ManagedIdentity(c.Request.Context())
	user := c.MustGet("user").(*models.User)
	allowed, err := user.CheckPerm(rt.Ctx, op)
	ginx.Dangerous(err)
	if !allowed {
		ginx.Bomb(http.StatusForbidden, "forbidden")
	}
	local, err := models.MyBusiGroupIds(rt.Ctx, identity.UserID)
	ginx.Dangerous(err)
	scoped := slices.DeleteFunc(local, func(id int64) bool { return id <= 0 || !slices.Contains(identity.Groups, id) })
	for _, id := range requested {
		if !slices.Contains(scoped, id) {
			ginx.Bomb(http.StatusForbidden, "forbidden")
		}
	}
	if len(requested) > 0 {
		return requested
	}
	return scoped
}

// The native alert form uses this list for its picker even when the operator
// has no notification-rule permission. Limit it to the caller's visible rules.
func (rt *Router) notificationRuleReadPerm() gin.HandlerFunc {
	permission := rt.perm("/notification-rules")
	return func(c *gin.Context) {
		if managedWeb(c) {
			me := c.MustGet("user").(*models.User)
			allowed, err := me.CheckPerm(rt.Ctx, "/notification-rules")
			ginx.Dangerous(err)
			if !allowed {
				ginx.NewRender(c).Data([]models.NotifyRule{}, nil)
				c.Abort()
				return
			}
		}
		permission(c)
	}
}
