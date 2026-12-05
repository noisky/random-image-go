package server

import (
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"runtime/debug"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"random-image-go/internal/config"
)

// RequestIDHeader 请求 ID 使用的标准 HTTP 头部名称。
const RequestIDHeader = "X-Request-ID"

// accessLogMetaKey 保存在 Gin 上下文中的业务访问日志键名。
const accessLogMetaKey = "access_log_meta"

// accessLogMeta 供业务路由透传给访问日志中间件的扩展字段。
type accessLogMeta struct {
	Group    string
	Format   string
	ImageURL string
}

// setAccessLogMeta 将图片业务维度字段写入当前请求上下文。
func setAccessLogMeta(c *gin.Context, meta accessLogMeta) {
	c.Set(accessLogMetaKey, meta)
}

// errorResponse 轻量标准错误响应体。
type errorResponse struct {
	Status    int    `json:"status"`
	Message   string `json:"message"`
	RequestID string `json:"request_id,omitempty"`
}

// writeError 输出统一 JSON 错误响应。
func writeError(c *gin.Context, status int, message string) {
	c.JSON(status, errorResponse{
		Status:    status,
		Message:   message,
		RequestID: RequestIDFromContext(c.Request.Context()),
	})
}

// requestIDMiddleware 生成或透传请求 ID 并写入上下文与响应头。
func requestIDMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		// 优先透传合法的客户端请求 ID，缺失或非法时自动生成新 UUID
		reqID := sanitizeRequestID(c.GetHeader(RequestIDHeader))
		if reqID == "" {
			u := uuid.New()
			reqID = hex.EncodeToString(u[:])
		}

		ctx := WithRequestID(c.Request.Context(), reqID)
		c.Request = c.Request.WithContext(ctx)
		c.Header(RequestIDHeader, reqID)
		c.Next()
	}
}

// sanitizeRequestID 校验并清洗客户端传入的请求 ID。
func sanitizeRequestID(raw string) string {
	s := strings.TrimSpace(raw)
	if len(s) == 0 || len(s) > 64 {
		return ""
	}
	// 限制为常见安全字符，防止日志注入或响应头异常
	for i := 0; i < len(s); i++ {
		ch := s[i]
		isAlphaNum := (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9')
		if !isAlphaNum && ch != '-' && ch != '_' && ch != '.' {
			return ""
		}
	}
	return s
}

// accessLogMiddleware 输出携带请求 ID 的结构化访问日志。
func accessLogMiddleware(log *slog.Logger) gin.HandlerFunc {
	if log == nil {
		log = slog.Default()
	}
	return func(c *gin.Context) {
		start := time.Now()
		path := c.Request.URL.Path
		query := c.Request.URL.RawQuery

		c.Next()

		latency := time.Since(start)
		status := c.Writer.Status()
		ctx := c.Request.Context()

		// 按响应状态码分级，并将正常健康检查降级为 Debug 以减少探活日志噪音
		level := slog.LevelInfo
		switch {
		case status >= http.StatusInternalServerError:
			level = slog.LevelError
		case status >= http.StatusBadRequest:
			level = slog.LevelWarn
		case path == config.DefaultHealthPath && status == http.StatusOK:
			level = slog.LevelDebug
		}

		attrs := []slog.Attr{
			slog.String("method", c.Request.Method),
			slog.String("path", path),
			slog.Int("status", status),
			slog.Float64("duration_ms", float64(latency.Microseconds())/1000.0),
			slog.String("client_ip", c.ClientIP()),
		}
		if route := c.FullPath(); route != "" {
			attrs = append(attrs, slog.String("route", route))
		}
		if rawMeta, ok := c.Get(accessLogMetaKey); ok {
			if meta, ok := rawMeta.(accessLogMeta); ok {
				if meta.Group != "" {
					attrs = append(attrs, slog.String("group", meta.Group))
				}
				if meta.Format != "" {
					attrs = append(attrs, slog.String("format", meta.Format))
				}
				if meta.ImageURL != "" {
					attrs = append(attrs, slog.String("image_url", meta.ImageURL))
				}
			}
		}
		if query != "" {
			attrs = append(attrs, slog.String("query", query))
		}
		log.LogAttrs(ctx, level, "http access", attrs...)
	}
}

// recoveryMiddleware 捕获未处理 Panic 并返回统一 500 响应。
func recoveryMiddleware(log *slog.Logger) gin.HandlerFunc {
	if log == nil {
		log = slog.Default()
	}
	return func(c *gin.Context) {
		defer func() {
			if rec := recover(); rec != nil {
				ctx := c.Request.Context()
				// 客户端主动断连引发的 broken pipe 仅记录警告，不按服务端故障处理
				if isBrokenPipe(rec) {
					log.WarnContext(ctx, "client disconnected",
						slog.String("path", c.Request.URL.Path),
						slog.Any("panic", rec),
					)
					c.Abort()
					return
				}

				log.ErrorContext(ctx, "panic recovered",
					slog.String("method", c.Request.Method),
					slog.String("path", c.Request.URL.Path),
					slog.String("panic", fmt.Sprint(rec)),
					slog.String("stack", string(debug.Stack())),
				)
				// 仅在响应尚未写出时补充统一 500 错误体，避免破坏已发送的数据流
				if !c.Writer.Written() {
					writeError(c, http.StatusInternalServerError, "internal server error")
				}
				c.Abort()
			}
		}()

		c.Next()
	}
}

// isBrokenPipe 判断 Panic 是否由客户端断开连接引起。
func isBrokenPipe(rec any) bool {
	err, ok := rec.(error)
	if !ok {
		return false
	}
	var opErr *net.OpError
	if errors.As(err, &opErr) {
		var sysErr *os.SyscallError
		if errors.As(opErr.Err, &sysErr) {
			msg := strings.ToLower(sysErr.Error())
			return strings.Contains(msg, "broken pipe") || strings.Contains(msg, "connection reset by peer")
		}
	}
	return false
}

// corsMiddleware 提供基于配置的跨域请求处理中间件。
func corsMiddleware(cfg config.CORSConfig) gin.HandlerFunc {
	// 启动时预计算白名单与头部字符串，避免每次请求重复拼接
	allowAll := false
	allowed := make(map[string]struct{}, len(cfg.AllowOrigins))
	for _, o := range cfg.AllowOrigins {
		if o == "*" {
			allowAll = true
		}
		allowed[o] = struct{}{}
	}

	methods := strings.Join(cfg.AllowMethods, ", ")
	headers := strings.Join(cfg.AllowHeaders, ", ")
	expose := strings.Join(cfg.ExposeHeaders, ", ")
	maxAge := ""
	if cfg.MaxAgeSeconds > 0 {
		maxAge = strconv.Itoa(cfg.MaxAgeSeconds)
	}

	return func(c *gin.Context) {
		origin := c.GetHeader("Origin")
		if origin != "" {
			if allowAll {
				c.Header("Access-Control-Allow-Origin", "*")
			} else if _, ok := allowed[origin]; ok {
				c.Header("Access-Control-Allow-Origin", origin)
				c.Header("Vary", "Origin")
			}
			if methods != "" {
				c.Header("Access-Control-Allow-Methods", methods)
			}
			if headers != "" {
				c.Header("Access-Control-Allow-Headers", headers)
			}
			if expose != "" {
				c.Header("Access-Control-Expose-Headers", expose)
			}
			if maxAge != "" {
				c.Header("Access-Control-Max-Age", maxAge)
			}
		}

		// 浏览器预检请求直接返回 204，不继续进入业务路由
		if c.Request.Method == http.MethodOptions {
			c.AbortWithStatus(http.StatusNoContent)
			return
		}
		c.Next()
	}
}
