package server

import (
	"log/slog"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"random-image-go/internal/config"
)

// NewEngine 构建并配置 Gin 引擎、中间件与基础健康检查路由。
func NewEngine(cfg *config.Config, log *slog.Logger) *gin.Engine {
	gin.SetMode(cfg.Server.Mode)

	r := gin.New()
	r.HandleMethodNotAllowed = true

	// 中间件顺序：RequestID -> AccessLog -> Recovery -> CORS
	r.Use(
		requestIDMiddleware(),
		accessLogMiddleware(log),
		recoveryMiddleware(log),
		corsMiddleware(cfg.CORS),
	)

	// 统一兜底处理未匹配路由与不支持的 HTTP 方法
	r.NoRoute(func(c *gin.Context) {
		writeError(c, http.StatusNotFound, "route not found")
	})
	r.NoMethod(func(c *gin.Context) {
		writeError(c, http.StatusMethodNotAllowed, "method not allowed")
	})

	// 固定保留路径：服务健康检查
	r.GET(config.DefaultHealthPath, handleHealthz(cfg.App))

	// TODO: 在此处挂载随机图片业务路由

	return r
}

// handleHealthz 返回服务存活状态。
func handleHealthz(appCfg config.AppConfig) gin.HandlerFunc {
	return func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{
			"status":     "up",
			"service":    appCfg.Name,
			"version":    appCfg.Version,
			"time":       time.Now().Format(time.RFC3339),
			"request_id": RequestIDFromContext(c.Request.Context()),
		})
	}
}
