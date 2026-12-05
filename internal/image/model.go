package image

import (
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"
)

var (
	// ErrInvalidGroupName 分组名称格式不合法。
	ErrInvalidGroupName = errors.New("invalid image group name")
	// ErrGroupNotFound 分组不存在或已被禁用。
	ErrGroupNotFound = errors.New("image group not found")
	// ErrEmptyGroup 分组内没有可用的图片地址。
	ErrEmptyGroup = errors.New("image group has no available images")
	// ErrInvalidURL 图片或跳转地址不是合法的 HTTP/HTTPS URL。
	ErrInvalidURL = errors.New("invalid http/https url")
)

// Group 图片分组 JSON 数据结构。
type Group struct {
	Name        string      `json:"name,omitempty"`
	Description string      `json:"description,omitempty"`
	Enabled     *bool       `json:"enabled,omitempty"`
	UpdatedAt   string      `json:"updated_at,omitempty"`
	Items       []ImageItem `json:"items"`
}

// ImageItem 单条图片记录 JSON 数据结构。
type ImageItem struct {
	ID      string `json:"id,omitempty"`
	URL     string `json:"url"`
	Title   string `json:"title,omitempty"`
	Enabled *bool  `json:"enabled,omitempty"`
}

// RefererPolicy 防盗链策略 JSON 数据结构。
type RefererPolicy struct {
	Enabled         bool     `json:"enabled"`
	AllowEmpty      bool     `json:"allow_empty"`
	AllowDomains    []string `json:"allow_domains"`
	ExcludeGroups   []string `json:"exclude_groups"`
	DenyRedirectURL string   `json:"deny_redirect_url"`
	UpdatedAt       string   `json:"updated_at,omitempty"`
}

// GroupSummary 分组元数据摘要，供后台列表展示与诊断使用。
type GroupSummary struct {
	Group       string `json:"group"`
	Name        string `json:"name,omitempty"`
	Description string `json:"description,omitempty"`
	Enabled     bool   `json:"enabled"`
	TotalCount  int    `json:"total_count"`
	ActiveCount int    `json:"active_count"`
	UpdatedAt   string `json:"updated_at,omitempty"`
}

// TodayResult 每日图片查询结果及零点缓存信息。
type TodayResult struct {
	URL          string
	Date         string
	NextMidnight time.Time
	TTLSeconds   int
}

// DefaultRefererPolicy 返回首次启动时自动生成的默认防盗链模板配置。
func DefaultRefererPolicy() RefererPolicy {
	return RefererPolicy{
		Enabled:         false,
		AllowEmpty:      true,
		AllowDomains:    []string{},
		ExcludeGroups:   []string{},
		DenyRedirectURL: "",
		UpdatedAt:       time.Now().Format(time.RFC3339),
	}
}

// IsEnabled 解析可选布尔指针，未填写时默认视为启用。
func IsEnabled(flag *bool) bool {
	if flag == nil {
		return true
	}
	return *flag
}

// IsValidGroupName 校验分组名是否仅包含安全的路径字符。
func IsValidGroupName(name string) bool {
	if len(name) == 0 || len(name) > 64 {
		return false
	}
	for i := 0; i < len(name); i++ {
		ch := name[i]
		isAlphaNum := (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9')
		if i == 0 && !isAlphaNum {
			return false
		}
		if !isAlphaNum && ch != '-' && ch != '_' {
			return false
		}
	}
	return true
}

// ValidateHTTPURL 校验并规范化 HTTP/HTTPS 地址，拒绝非法协议与控制字符。
func ValidateHTTPURL(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", fmt.Errorf("%w: empty url", ErrInvalidURL)
	}
	for i := 0; i < len(trimmed); i++ {
		if trimmed[i] <= 0x1f || trimmed[i] == 0x7f {
			return "", fmt.Errorf("%w: contains control character", ErrInvalidURL)
		}
	}

	parsed, err := url.Parse(trimmed)
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrInvalidURL, err)
	}
	scheme := strings.ToLower(parsed.Scheme)
	if scheme != "http" && scheme != "https" {
		return "", fmt.Errorf("%w: unsupported scheme %q", ErrInvalidURL, parsed.Scheme)
	}
	if parsed.Host == "" || parsed.Hostname() == "" {
		return "", fmt.Errorf("%w: missing host", ErrInvalidURL)
	}
	return trimmed, nil
}

// NormalizeDomain 清洗并小写化白名单域名。
func NormalizeDomain(raw string) string {
	d := strings.ToLower(strings.TrimSpace(raw))
	d = strings.TrimPrefix(d, ".")
	return d
}
