package server

import (
	_ "embed"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"random-image-go/internal/config"
	"random-image-go/internal/image"
	"random-image-go/internal/stats"
)

//go:embed web/index.html
var homePageHTML []byte

// groupStatsItem 首页展示的单个启用分组及调用统计信息。
type groupStatsItem struct {
	Group         string `json:"group"`
	Name          string `json:"name,omitempty"`
	Description   string `json:"description,omitempty"`
	ActiveCount   int    `json:"active_count"`
	TotalCount    int    `json:"total_count"`
	TodayCalls    int64  `json:"today_calls"`
	Last30DCalls  int64  `json:"last_30d_calls"`
}

// handleHomePage 返回内嵌的服务简介与运行统计首页。
func handleHomePage() gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Header("Cache-Control", "no-cache")
		c.Data(http.StatusOK, "text/html; charset=utf-8", homePageHTML)
	}
}

// handleStatsAPI 返回服务运行状态、分组概览与接口调用统计 JSON。
func handleStatsAPI(cfg *config.Config, imgSvc *image.Service, statsStore *stats.Store, startedAt time.Time) gin.HandlerFunc {
	return func(c *gin.Context) {
		now := time.Now()
		var summary stats.Summary
		if statsStore != nil {
			summary = statsStore.Summary(now)
		}

		groups := make([]groupStatsItem, 0)
		refererEnabled := false
		if imgSvc != nil {
			refererEnabled = imgSvc.RefererEnabled()
			for _, g := range imgSvc.ListGroups() {
				if !g.Enabled {
					continue
				}
				groups = append(groups, groupStatsItem{
					Group:        g.Group,
					Name:         g.Name,
					Description:  g.Description,
					ActiveCount:  g.ActiveCount,
					TotalCount:   g.TotalCount,
					TodayCalls:   summary.TodayByGroup[g.Group],
					Last30DCalls: summary.Last30ByGroup[g.Group],
				})
			}
		}

		c.Header("Cache-Control", "no-store")
		c.JSON(http.StatusOK, gin.H{
			"service": gin.H{
				"name":            cfg.App.Name,
				"version":         cfg.App.Version,
				"status":          "up",
				"started_at":      startedAt.Format("2006-01-02 15:04:05"),
				"uptime_seconds":  int64(now.Sub(startedAt).Seconds()),
				"timezone":        cfg.Image.Timezone,
				"watch_enabled":   cfg.Image.Watch,
				"referer_enabled": refererEnabled,
				"retention_days":  cfg.Stats.RetentionDays,
			},
			"stats":      summary,
			"groups":     groups,
			"request_id": RequestIDFromContext(c.Request.Context()),
		})
	}
}
