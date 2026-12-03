package router

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	dskittypes "github.com/ccfos/nightingale/v6/dskit/types"
	"github.com/ccfos/nightingale/v6/models"
	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt"
	"github.com/google/uuid"
)

const reportTokenPrefix = "n9e-report:"
const reportTokenAudience = "n9e:report-read"

type reportRequestKey struct{}

// IsReportRequest only recognizes a principal installed by the shared verifier.
func IsReportRequest(c *gin.Context) bool {
	return c.Request.Context().Value(reportRequestKey{}) == true
}

func reportSigningKey(sessionKey string) []byte {
	mac := hmac.New(sha256.New, []byte(sessionKey))
	mac.Write([]byte(reportTokenAudience))
	return mac.Sum(nil)
}

func (rt *Router) IssueManagedAccessToken(ctx context.Context, user *models.User) (string, time.Duration, error) {
	if user == nil || user.IsDisabled() || !user.IsReportService() || user.Id == 0 ||
		rt.HTTP.JWTAuth.SigningKey == "" || rt.Redis == nil {
		return "", 0, errors.New("managed identity is unavailable")
	}
	lifetime := min(time.Duration(rt.HTTP.JWTAuth.AccessExpired)*time.Minute, 5*time.Minute)
	expires := time.Now().Add(lifetime).Truncate(time.Second)
	ttl := time.Until(expires)
	if ttl <= 0 {
		return "", 0, errors.New("managed access token lifetime is invalid")
	}

	claims := jwt.StandardClaims{
		Id: uuid.NewString(), Subject: strconv.FormatInt(user.Id, 10), Audience: reportTokenAudience, ExpiresAt: expires.Unix(),
	}
	token, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString(reportSigningKey(rt.HTTP.JWTAuth.SigningKey))
	if err != nil {
		return "", 0, err
	}
	if err := rt.Redis.Set(ctx, rt.wrapJwtKey("report-access:"+claims.Id), claims.Subject, ttl).Err(); err != nil {
		return "", 0, err
	}
	return reportTokenPrefix + token, ttl, nil
}

// ReportAuthMiddleware is installed before both product routers. It is the
// only way a managed identity can acquire a request principal.
func (rt *Router) ReportAuthMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		raw, report := strings.CutPrefix(rt.extractToken(c.Request), reportTokenPrefix)
		if !report {
			c.Next()
			return
		}
		if !isReportReadRoute(c) {
			c.AbortWithStatus(http.StatusForbidden)
			return
		}
		if rt.Redis == nil || rt.HTTP.JWTAuth.SigningKey == "" {
			c.AbortWithStatus(http.StatusUnauthorized)
			return
		}

		var claims jwt.StandardClaims
		token, err := jwt.ParseWithClaims(raw, &claims, func(t *jwt.Token) (interface{}, error) {
			if t.Method != jwt.SigningMethodHS256 {
				return nil, errors.New("invalid report signing method")
			}
			return reportSigningKey(rt.HTTP.JWTAuth.SigningKey), nil
		})
		if err != nil || !token.Valid || claims.Audience != reportTokenAudience || claims.Id == "" || claims.ExpiresAt <= time.Now().Unix() {
			c.AbortWithStatus(http.StatusUnauthorized)
			return
		}
		id, err := strconv.ParseInt(claims.Subject, 10, 64)
		if err != nil || id <= 0 {
			c.AbortWithStatus(http.StatusUnauthorized)
			return
		}

		request := c.Request.Context()
		subject, err := rt.Redis.Get(request, rt.wrapJwtKey("report-access:"+claims.Id)).Result()
		if err != nil || subject != claims.Subject {
			c.AbortWithStatus(http.StatusUnauthorized)
			return
		}
		user, err := models.UserGetById(rt.Ctx.WithContext(request), id)
		if err != nil || user == nil || user.IsDisabled() || !user.IsReportService() {
			c.AbortWithStatus(http.StatusUnauthorized)
			return
		}
		c.Set("userid", user.Id)
		c.Set("username", user.Username)
		request = context.WithValue(request, reportRequestKey{}, true)
		call, _ := dskittypes.CallContextFromCtx(request)
		call.EnforceReadOnly = true
		c.Request = c.Request.WithContext(dskittypes.WithCallContext(request, call))
		// Downstream query proxies should receive only their datasource credentials.
		c.Request.Header.Del("Authorization")
		c.Next()
	}
}

func isReportReadRoute(c *gin.Context) bool {
	switch c.FullPath() {
	case "/api/n9e/proxy/:id/*url", "/api/n9e-plus/proxy/:id/*url":
		return IsReadOnlyProxyPath(c.Request.Method, c.Param("url"))
	}
	switch c.Request.Method {
	case http.MethodGet:
		switch c.FullPath() {
		case "/api/n9e/site-info", "/api/n9e/install-date", "/api/n9e/versions", "/api/n9e/self/profile",
			"/api/n9e/self/perms", "/api/n9e-plus/self/perms", "/api/n9e-plus/license",
			"/api/n9e/busi-groups", "/api/n9e/datasource/brief", "/api/n9e/boards",
			"/api/n9e/board/:bid", "/api/n9e/board/:bid/pure", "/api/n9e/dashboard-annotations",
			"/api/n9e/alert-cur-event/:eid", "/api/n9e/alert-his-event/:eid", "/api/n9e/event-notify-records/:eid",
			"/api/n9e/embedded-product", "/api/n9e-plus/es-index-pattern-list", "/api/n9e-plus/notification":
			return true
		}
	case http.MethodPost:
		switch c.FullPath() {
		case "/api/n9e/datasource/query", "/api/n9e/builtin-boards-detail", "/api/n9e/query-range-batch", "/api/n9e/query-instant-batch",
			"/api/n9e-plus/query-range-batch", "/api/n9e-plus/query-instant-batch", "/api/n9e-plus/query-batch",
			"/api/n9e-plus/v2/query-batch", "/api/n9e-plus/log-query-batch", "/api/n9e-plus/logs-query", "/api/n9e-plus/ds-query",
			"/api/n9e-plus/event-ts-query", "/api/n9e-plus/event-log-query", "/api/n9e-plus/event-enrich-data-preview",
			"/api/n9e-plus/es-variable", "/api/n9e-plus/zabbix-groups", "/api/n9e-plus/zabbix-hosts", "/api/n9e-plus/zabbix-apps",
			"/api/n9e-plus/zabbix-items", "/api/n9e-plus/zabbix-filter-items", "/api/n9e-plus/zabbix-version",
			"/api/n9e-plus/cloudwatch-regions", "/api/n9e-plus/cloudwatch-namespaces", "/api/n9e-plus/cloudwatch-metric-names",
			"/api/n9e-plus/cloudwatch-dimension-keys", "/api/n9e-plus/cloudwatch-dimension-values", "/api/n9e-plus/cloudwatch-logs-query":
			return true
		}
	}
	return false
}
