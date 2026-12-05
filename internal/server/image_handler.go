package server

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"random-image-go/internal/image"
	"random-image-go/internal/stats"
)

// handleRandomImage 处理随机图片请求，默认返回 302 重定向并禁用缓存。
func handleRandomImage(svc *image.Service, statsStore *stats.Store) gin.HandlerFunc {
	return func(c *gin.Context) {
		group := c.Param("group")
		useJSON := isJSONFormat(c)
		format := responseFormatName(useJSON)
		setAccessLogMeta(c, accessLogMeta{Group: group, Format: format})

		imgURL, err := svc.Random(group)
		if err != nil {
			writeImageError(c, err)
			return
		}
		if statsStore != nil && c.Request.Method == http.MethodGet {
			statsStore.Record(stats.APIRandom, group)
		}
		setAccessLogMeta(c, accessLogMeta{Group: group, Format: format, ImageURL: imgURL})

		c.Header("Cache-Control", "no-store, no-cache, must-revalidate")
		if useJSON {
			c.JSON(http.StatusOK, gin.H{
				"group":      group,
				"url":        imgURL,
				"request_id": RequestIDFromContext(c.Request.Context()),
			})
			return
		}
		c.Redirect(http.StatusFound, imgURL)
	}
}

// handleTodayImage 处理每日图片请求，默认返回 302 重定向并设置缓存至次日零点。
func handleTodayImage(svc *image.Service, statsStore *stats.Store) gin.HandlerFunc {
	return func(c *gin.Context) {
		group := c.Param("group")
		useJSON := isJSONFormat(c)
		format := responseFormatName(useJSON)
		setAccessLogMeta(c, accessLogMeta{Group: group, Format: format})

		res, err := svc.Today(group, time.Now())
		if err != nil {
			writeImageError(c, err)
			return
		}
		if statsStore != nil && c.Request.Method == http.MethodGet {
			statsStore.Record(stats.APIToday, group)
		}
		setAccessLogMeta(c, accessLogMeta{Group: group, Format: format, ImageURL: res.URL})

		c.Header("Cache-Control", fmt.Sprintf("public, max-age=%d", res.TTLSeconds))
		c.Header("Expires", res.NextMidnight.UTC().Format(http.TimeFormat))
		if useJSON {
			c.JSON(http.StatusOK, gin.H{
				"group":      group,
				"url":        res.URL,
				"date":       res.Date,
				"request_id": RequestIDFromContext(c.Request.Context()),
			})
			return
		}
		c.Redirect(http.StatusFound, res.URL)
	}
}

// responseFormatName 返回供访问日志记录的响应格式标识。
func responseFormatName(useJSON bool) string {
	if useJSON {
		return "json"
	}
	return "redirect"
}

// isJSONFormat 判断客户端是否通过 format=json 请求返回 JSON 元数据。
func isJSONFormat(c *gin.Context) bool {
	return strings.EqualFold(strings.TrimSpace(c.Query("format")), "json")
}

// writeImageError 将图片业务领域错误映射为统一的 HTTP 状态码与 JSON 响应。
func writeImageError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, image.ErrInvalidGroupName):
		writeError(c, http.StatusBadRequest, err.Error())
	case errors.Is(err, image.ErrGroupNotFound), errors.Is(err, image.ErrEmptyGroup):
		writeError(c, http.StatusNotFound, err.Error())
	default:
		writeError(c, http.StatusInternalServerError, "internal server error")
	}
}
