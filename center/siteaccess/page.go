package siteaccess

import (
	"github.com/gin-gonic/gin"
	"net/http"
)

func serveUIFile(c *gin.Context, assets http.FileSystem, name string, missingStatus int) {
	c.Header("Cache-Control", "no-store")
	c.Header("Referrer-Policy", "no-referrer")
	c.Header("X-Content-Type-Options", "nosniff")
	if assets == nil {
		c.Status(missingStatus)
		return
	}
	file, err := assets.Open("/" + name)
	if err != nil {
		c.Status(missingStatus)
		return
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		c.Status(missingStatus)
		return
	}
	http.ServeContent(c.Writer, c.Request, name, info.ModTime(), file)
}
