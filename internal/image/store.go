package image

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// compiledGroup 内存快照中预编译后的单个图片分组数据。
type compiledGroup struct {
	meta       Group
	activeURLs []string
	totalCount int
	enabled    bool
	hash       [32]byte
}

// compiledReferer 内存快照中预编译后的防盗链策略。
type compiledReferer struct {
	policy          RefererPolicy
	domains         []string
	excludeSet      map[string]struct{}
	denyRedirectURL string
	exists          bool
	hash            [32]byte
}

// snapshot 供读路径无锁访问的不可变内存快照。
type snapshot struct {
	groups  map[string]*compiledGroup
	referer *compiledReferer
}

// Store 维护图片分组与防盗链配置的无锁内存快照及 SHA-256 摘要去重。
type Store struct {
	repo    Repository
	log     *slog.Logger
	writeMu sync.Mutex
	snap    atomic.Pointer[snapshot]
}

// NewStore 创建图片数据快照管理器并初始化默认空快照。
func NewStore(repo Repository, log *slog.Logger) *Store {
	if log == nil {
		log = slog.Default()
	}
	s := &Store{
		repo: repo,
		log:  log,
	}
	s.snap.Store(&snapshot{
		groups:  make(map[string]*compiledGroup),
		referer: compileRefererPolicy(DefaultRefererPolicy(), [32]byte{}, false, log),
	})
	return s
}

// LoadAll 首次启动时初始化目录、加载全量分组与防盗链配置并打印中文日志。
func (s *Store) LoadAll() error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()

	createdDirs, err := s.repo.EnsureDirs()
	if err != nil {
		return fmt.Errorf("ensure image data dirs: %w", err)
	}
	for _, dir := range createdDirs {
		s.log.Info("数据目录不存在，已自动创建", slog.String("dir", dir))
	}

	groupNames, err := s.repo.ListGroupNames()
	if err != nil {
		return fmt.Errorf("list image groups: %w", err)
	}

	groups := make(map[string]*compiledGroup, len(groupNames))
	loadedNames := make([]string, 0, len(groupNames))
	totalImages := 0
	activeImages := 0

	for _, name := range groupNames {
		doc, readErr := s.repo.ReadGroupRaw(name)
		if readErr != nil {
			s.log.Error("图片分组文件读取失败，已跳过",
				slog.String("group", name),
				slog.String("error", readErr.Error()),
			)
			continue
		}

		compiled, parseErr := s.parseAndCompileGroup(name, doc)
		if parseErr != nil {
			s.log.Error("图片分组文件解析失败，已跳过",
				slog.String("group", name),
				slog.String("error", parseErr.Error()),
			)
			continue
		}

		groups[name] = compiled
		loadedNames = append(loadedNames, name)
		totalImages += compiled.totalCount
		if compiled.enabled {
			activeImages += len(compiled.activeURLs)
		}
	}

	refCompiled := s.loadOrInitRefererLocked()
	s.snap.Store(&snapshot{
		groups:  groups,
		referer: refCompiled,
	})

	s.log.Info("图片分组数据加载完成",
		slog.String("dir", s.repo.GroupsDir()),
		slog.Int("group_count", len(groups)),
		slog.Int("total_images", totalImages),
		slog.Int("active_images", activeImages),
		slog.Any("groups", loadedNames),
	)
	s.log.Info("防盗链配置加载完成",
		slog.String("file", s.repo.RefererPath()),
		slog.Bool("enabled", refCompiled.policy.Enabled),
		slog.Bool("allow_empty", refCompiled.policy.AllowEmpty),
		slog.Int("domain_count", len(refCompiled.domains)),
		slog.Int("exclude_group_count", len(refCompiled.excludeSet)),
	)
	return nil
}

// ReloadGroup 重新加载单个分组文件，内容摘要未变化时自动跳过，解析失败时保留旧快照。
func (s *Store) ReloadGroup(group string) {
	if !IsValidGroupName(group) {
		return
	}

	s.writeMu.Lock()
	defer s.writeMu.Unlock()

	cur := s.snap.Load()
	doc, err := s.repo.ReadGroupRaw(group)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			if _, existed := cur.groups[group]; !existed {
				return
			}
			nextGroups := cloneGroupMap(cur.groups)
			delete(nextGroups, group)
			s.snap.Store(&snapshot{groups: nextGroups, referer: cur.referer})
			s.log.Info("检测到图片分组文件已删除，已从内存移除", slog.String("group", group))
			return
		}
		s.log.Error("图片分组热重载读取失败，保留旧快照继续服务",
			slog.String("group", group),
			slog.String("error", err.Error()),
		)
		return
	}

	// 文件内容 SHA-256 摘要未变化，跳过重复刷新与日志输出
	if old, ok := cur.groups[group]; ok && old.hash == doc.Hash {
		return
	}

	compiled, err := s.parseAndCompileGroup(group, doc)
	if err != nil {
		s.log.Error("图片分组热重载解析失败，保留旧快照继续服务",
			slog.String("group", group),
			slog.String("error", err.Error()),
		)
		return
	}

	nextGroups := cloneGroupMap(cur.groups)
	nextGroups[group] = compiled
	s.snap.Store(&snapshot{groups: nextGroups, referer: cur.referer})

	s.log.Info("图片分组热重载完成",
		slog.String("group", group),
		slog.Bool("enabled", compiled.enabled),
		slog.Int("total_images", compiled.totalCount),
		slog.Int("active_images", len(compiled.activeURLs)),
	)
}

// ReloadReferer 重新加载防盗链配置文件，内容摘要未变化时跳过，解析失败时保留旧快照。
func (s *Store) ReloadReferer() {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()

	cur := s.snap.Load()
	doc, exists, err := s.repo.ReadRefererRaw()
	if err != nil {
		s.log.Error("防盗链配置热重载读取失败，保留旧快照继续服务",
			slog.String("file", s.repo.RefererPath()),
			slog.String("error", err.Error()),
		)
		return
	}

	if !exists {
		if !cur.referer.exists {
			return
		}
		fallback := compileRefererPolicy(DefaultRefererPolicy(), [32]byte{}, false, s.log)
		s.snap.Store(&snapshot{groups: cur.groups, referer: fallback})
		s.log.Info("检测到防盗链配置文件已删除，已回退为默认未启用状态", slog.String("file", s.repo.RefererPath()))
		return
	}

	// 文件内容 SHA-256 摘要未变化，跳过重复刷新与日志输出
	if cur.referer.exists && cur.referer.hash == doc.Hash {
		return
	}

	var policy RefererPolicy
	if err := json.Unmarshal(doc.Data, &policy); err != nil {
		s.log.Error("防盗链配置热重载解析失败，保留旧快照继续服务",
			slog.String("file", s.repo.RefererPath()),
			slog.String("error", err.Error()),
		)
		return
	}

	compiled := compileRefererPolicy(policy, doc.Hash, true, s.log)
	s.snap.Store(&snapshot{groups: cur.groups, referer: compiled})

	s.log.Info("防盗链配置热重载完成",
		slog.Bool("enabled", compiled.policy.Enabled),
		slog.Bool("allow_empty", compiled.policy.AllowEmpty),
		slog.Int("domain_count", len(compiled.domains)),
		slog.Int("exclude_group_count", len(compiled.excludeSet)),
	)
}

// SaveGroup 校验并原子保存指定图片分组，随后立即更新内存快照供后台管理调用。
func (s *Store) SaveGroup(group string, data Group) error {
	if !IsValidGroupName(group) {
		return ErrInvalidGroupName
	}

	// 严格校验写入的所有图片 URL
	for i := range data.Items {
		validURL, err := ValidateHTTPURL(data.Items[i].URL)
		if err != nil {
			return fmt.Errorf("items[%d].url: %w", i, err)
		}
		data.Items[i].URL = validURL
	}
	if strings.TrimSpace(data.UpdatedAt) == "" {
		data.UpdatedAt = time.Now().Format(time.RFC3339)
	}

	s.writeMu.Lock()
	defer s.writeMu.Unlock()

	doc, err := s.repo.WriteGroup(group, data)
	if err != nil {
		return fmt.Errorf("write group %s: %w", group, err)
	}

	compiled := s.compileGroup(group, data, doc.Hash)
	cur := s.snap.Load()
	nextGroups := cloneGroupMap(cur.groups)
	nextGroups[group] = compiled
	s.snap.Store(&snapshot{groups: nextGroups, referer: cur.referer})
	return nil
}

// DeleteGroup 删除指定图片分组文件并立即从内存快照中移除。
func (s *Store) DeleteGroup(group string) error {
	if !IsValidGroupName(group) {
		return ErrInvalidGroupName
	}

	s.writeMu.Lock()
	defer s.writeMu.Unlock()

	if err := s.repo.DeleteGroup(group); err != nil {
		return err
	}

	cur := s.snap.Load()
	if _, ok := cur.groups[group]; !ok {
		return nil
	}
	nextGroups := cloneGroupMap(cur.groups)
	delete(nextGroups, group)
	s.snap.Store(&snapshot{groups: nextGroups, referer: cur.referer})
	return nil
}

// SaveReferer 校验并原子保存防盗链配置，随后立即更新内存快照。
func (s *Store) SaveReferer(policy RefererPolicy) error {
	if trimmed := strings.TrimSpace(policy.DenyRedirectURL); trimmed != "" {
		validURL, err := ValidateHTTPURL(trimmed)
		if err != nil {
			return fmt.Errorf("deny_redirect_url: %w", err)
		}
		policy.DenyRedirectURL = validURL
	}
	if strings.TrimSpace(policy.UpdatedAt) == "" {
		policy.UpdatedAt = time.Now().Format(time.RFC3339)
	}

	s.writeMu.Lock()
	defer s.writeMu.Unlock()

	doc, err := s.repo.WriteReferer(policy)
	if err != nil {
		return fmt.Errorf("write referer policy: %w", err)
	}

	compiled := compileRefererPolicy(policy, doc.Hash, true, s.log)
	cur := s.snap.Load()
	s.snap.Store(&snapshot{groups: cur.groups, referer: compiled})
	return nil
}

// ListSummaries 无锁读取当前所有分组的元数据摘要。
func (s *Store) ListSummaries() []GroupSummary {
	cur := s.snap.Load()
	res := make([]GroupSummary, 0, len(cur.groups))
	for name, g := range cur.groups {
		res = append(res, GroupSummary{
			Group:       name,
			Name:        g.meta.Name,
			Description: g.meta.Description,
			Enabled:     g.enabled,
			TotalCount:  g.totalCount,
			ActiveCount: len(g.activeURLs),
			UpdatedAt:   g.meta.UpdatedAt,
		})
	}
	sort.Slice(res, func(i, j int) bool {
		return res[i].Group < res[j].Group
	})
	return res
}

// snapshot 返回当前最新的不可变内存快照。
func (s *Store) snapshot() *snapshot {
	return s.snap.Load()
}

// loadOrInitRefererLocked 在持有写锁时加载防盗链配置，文件缺失则自动生成默认模板。
func (s *Store) loadOrInitRefererLocked() *compiledReferer {
	doc, exists, err := s.repo.ReadRefererRaw()
	if err != nil {
		s.log.Error("防盗链配置文件读取失败，回退默认未启用策略",
			slog.String("file", s.repo.RefererPath()),
			slog.String("error", err.Error()),
		)
		return compileRefererPolicy(DefaultRefererPolicy(), [32]byte{}, false, s.log)
	}

	if !exists {
		defPolicy := DefaultRefererPolicy()
		writtenDoc, writeErr := s.repo.WriteReferer(defPolicy)
		if writeErr != nil {
			s.log.Warn("未检测到防盗链配置文件，自动生成默认模板失败，将按未启用状态运行",
				slog.String("file", s.repo.RefererPath()),
				slog.String("error", writeErr.Error()),
			)
			return compileRefererPolicy(defPolicy, [32]byte{}, false, s.log)
		}
		s.log.Info("未检测到防盗链配置文件，已自动生成默认模板", slog.String("file", s.repo.RefererPath()))
		return compileRefererPolicy(defPolicy, writtenDoc.Hash, true, s.log)
	}

	var policy RefererPolicy
	if err := json.Unmarshal(doc.Data, &policy); err != nil {
		s.log.Error("防盗链配置文件解析失败，回退默认未启用策略",
			slog.String("file", s.repo.RefererPath()),
			slog.String("error", err.Error()),
		)
		return compileRefererPolicy(DefaultRefererPolicy(), [32]byte{}, false, s.log)
	}
	return compileRefererPolicy(policy, doc.Hash, true, s.log)
}

// parseAndCompileGroup 反序列化分组 JSON 并编译为只读快照节点。
func (s *Store) parseAndCompileGroup(group string, doc RawDocument) (*compiledGroup, error) {
	var data Group
	if err := json.Unmarshal(doc.Data, &data); err != nil {
		return nil, err
	}
	return s.compileGroup(group, data, doc.Hash), nil
}

// compileGroup 过滤禁用项与非法 URL，构造供读路径直接使用的分组快照。
func (s *Store) compileGroup(group string, data Group, hash [32]byte) *compiledGroup {
	active := make([]string, 0, len(data.Items))
	for i, item := range data.Items {
		if !IsEnabled(item.Enabled) {
			continue
		}
		validURL, err := ValidateHTTPURL(item.URL)
		if err != nil {
			s.log.Warn("图片分组包含非法 URL，已跳过",
				slog.String("group", group),
				slog.Int("index", i),
				slog.String("url", item.URL),
				slog.String("reason", err.Error()),
			)
			continue
		}
		active = append(active, validURL)
	}

	return &compiledGroup{
		meta:       data,
		activeURLs: active,
		totalCount: len(data.Items),
		enabled:    IsEnabled(data.Enabled),
		hash:       hash,
	}
}

// compileRefererPolicy 预清洗白名单域名、豁免分组与未授权跳转地址。
func compileRefererPolicy(policy RefererPolicy, hash [32]byte, exists bool, log *slog.Logger) *compiledReferer {
	domains := make([]string, 0, len(policy.AllowDomains))
	seenDomains := make(map[string]struct{}, len(policy.AllowDomains))
	for _, raw := range policy.AllowDomains {
		d := NormalizeDomain(raw)
		if d == "" {
			continue
		}
		if _, ok := seenDomains[d]; ok {
			continue
		}
		seenDomains[d] = struct{}{}
		domains = append(domains, d)
	}

	excludeSet := make(map[string]struct{}, len(policy.ExcludeGroups))
	for _, raw := range policy.ExcludeGroups {
		g := strings.TrimSpace(raw)
		if g != "" {
			excludeSet[g] = struct{}{}
		}
	}

	denyRedirectURL := ""
	if trimmed := strings.TrimSpace(policy.DenyRedirectURL); trimmed != "" {
		validURL, err := ValidateHTTPURL(trimmed)
		if err != nil {
			if log != nil {
				log.Warn("防盗链 deny_redirect_url 不合法，将改为返回 403 JSON",
					slog.String("url", trimmed),
					slog.String("reason", err.Error()),
				)
			}
		} else {
			denyRedirectURL = validURL
		}
	}

	return &compiledReferer{
		policy:          policy,
		domains:         domains,
		excludeSet:      excludeSet,
		denyRedirectURL: denyRedirectURL,
		exists:          exists,
		hash:            hash,
	}
}

// cloneGroupMap 浅拷贝分组快照映射，保证旧快照在并发读期间完全不可变。
func cloneGroupMap(src map[string]*compiledGroup) map[string]*compiledGroup {
	dst := make(map[string]*compiledGroup, len(src))
	for k, v := range src {
		dst[k] = v
	}
	return dst
}
