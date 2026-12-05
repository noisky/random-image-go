package server

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"random-image-go/internal/image"
)

// refererMiddleware 基于图片服务防盗链策略校验请求的 Referer 头。
func refererMiddleware(svc *image.Service) gin.HandlerFunc {
	return func(c *gin.Context) {
		if svc == nil {
			c.Next()
			return
		}

		group := c.Param("group")
		referer := c.GetHeader("Referer")
		allowed, denyRedirectURL := svc.CheckReferer(group, referer)
		if allowed {
			c.Next()
			return
		}

		setAccessLogMeta(c, accessLogMeta{Group: group})

		if denyRedirectURL != "" {
			c.Header("Cache-Control", "no-store")
			c.Redirect(http.StatusFound, denyRedirectURL)
			c.Abort()
			return
		}

		writeError(c, http.StatusForbidden, "referer not allowed")
		c.Abort()
	}
}
