package server

import (
	"log/slog"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"random-image-go/internal/config"
	"random-image-go/internal/image"
	"random-image-go/internal/stats"
)

// NewEngine 构建并配置 Gin 引擎、中间件、首页、健康检查及图片业务路由。
func NewEngine(cfg *config.Config, log *slog.Logger, imgSvc *image.Service, statsStore *stats.Store) *gin.Engine {
	gin.SetMode(cfg.Server.Mode)
	startedAt := time.Now()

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

	// 固定保留路径：首页、运行统计接口与服务健康检查
	r.GET("/", handleHomePage())
	r.HEAD("/", handleHomePage())
	r.GET("/api/stats", handleStatsAPI(cfg, imgSvc, statsStore, startedAt))
	r.GET(config.DefaultHealthPath, handleHealthz(cfg.App))

	// 挂载随机图片与每日图片业务路由（仅对图片路由组启用防盗链中间件）
	if imgSvc != nil {
		imgGroup := r.Group("", refererMiddleware(imgSvc))
		imgGroup.GET("/random/:group", handleRandomImage(imgSvc, statsStore))
		imgGroup.HEAD("/random/:group", handleRandomImage(imgSvc, statsStore))
		imgGroup.GET("/today/:group", handleTodayImage(imgSvc, statsStore))
		imgGroup.HEAD("/today/:group", handleTodayImage(imgSvc, statsStore))
	}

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
