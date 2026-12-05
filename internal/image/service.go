package image

import (
	"math/rand/v2"
	"net/url"
	"strings"
	"time"
)

// Service 提供随机图片、每日图片、防盗链校验及后台管理读写能力。
type Service struct {
	store *Store
	loc   *time.Location
}

// NewService 创建图片业务服务实例。
func NewService(store *Store, loc *time.Location) *Service {
	if loc == nil {
		loc = time.Local
	}
	return &Service{
		store: store,
		loc:   loc,
	}
}

// Random 从指定图片分组的有效列表中随机返回一张图片 URL。
func (s *Service) Random(group string) (string, error) {
	urls, err := s.activeGroupURLs(group)
	if err != nil {
		return "", err
	}
	return urls[rand.IntN(len(urls))], nil
}

// Today 按目标时区的绝对自然日取模返回指定分组的当日图片及零点缓存时长。
func (s *Service) Today(group string, now time.Time) (TodayResult, error) {
	urls, err := s.activeGroupURLs(group)
	if err != nil {
		return TodayResult{}, err
	}

	localNow := now.In(s.loc)
	y, m, d := localNow.Date()
	// 将本地自然日转为 UTC 零点计算绝对天数，消除夏令时带来的非 86400 秒偏差
	days := time.Date(y, m, d, 0, 0, 0, 0, time.UTC).Unix() / 86400
	n := int64(len(urls))
	idx := int(((days % n) + n) % n)

	nextMidnight := time.Date(y, m, d+1, 0, 0, 0, 0, s.loc)
	ttl := int(nextMidnight.Sub(localNow).Seconds())
	if ttl < 1 {
		ttl = 1
	}

	return TodayResult{
		URL:          urls[idx],
		Date:         localNow.Format("2006-01-02"),
		NextMidnight: nextMidnight,
		TTLSeconds:   ttl,
	}, nil
}

// CheckReferer 校验请求 Referer 是否允许访问指定分组，拒绝时返回可选跳转地址。
func (s *Service) CheckReferer(group, referer string) (bool, string) {
	ref := s.store.snapshot().referer
	if ref == nil || !ref.policy.Enabled {
		return true, ""
	}
	if _, excluded := ref.excludeSet[group]; excluded {
		return true, ""
	}

	trimmedRef := strings.TrimSpace(referer)
	if trimmedRef == "" {
		if ref.policy.AllowEmpty {
			return true, ""
		}
		return false, ref.denyRedirectURL
	}
	if len(ref.domains) == 0 {
		return true, ""
	}

	parsed, err := url.Parse(trimmedRef)
	if err != nil {
		return false, ref.denyRedirectURL
	}
	host := strings.ToLower(parsed.Hostname())
	if host == "" {
		return false, ref.denyRedirectURL
	}

	for _, domain := range ref.domains {
		if host == domain || strings.HasSuffix(host, "."+domain) {
			return true, ""
		}
	}
	return false, ref.denyRedirectURL
}

// ListGroups 返回当前所有已加载分组的摘要信息。
func (s *Service) ListGroups() []GroupSummary {
	return s.store.ListSummaries()
}

// RefererEnabled 返回当前防盗链保护是否处于开启状态。
func (s *Service) RefererEnabled() bool {
	ref := s.store.snapshot().referer
	return ref != nil && ref.policy.Enabled
}

// SaveGroup 校验并持久化指定图片分组，同时原子刷新内存快照。
func (s *Service) SaveGroup(group string, data Group) error {
	return s.store.SaveGroup(group, data)
}

// DeleteGroup 删除指定图片分组并同步更新内存快照。
func (s *Service) DeleteGroup(group string) error {
	return s.store.DeleteGroup(group)
}

// SaveReferer 校验并持久化防盗链配置，同时原子刷新内存快照。
func (s *Service) SaveReferer(policy RefererPolicy) error {
	return s.store.SaveReferer(policy)
}

// activeGroupURLs 无锁获取指定分组的有效图片 URL 列表。
func (s *Service) activeGroupURLs(group string) ([]string, error) {
	if !IsValidGroupName(group) {
		return nil, ErrInvalidGroupName
	}
	g, ok := s.store.snapshot().groups[group]
	if !ok || !g.enabled {
		return nil, ErrGroupNotFound
	}
	if len(g.activeURLs) == 0 {
		return nil, ErrEmptyGroup
	}
	return g.activeURLs, nil
}
