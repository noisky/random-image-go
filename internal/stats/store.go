package stats

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// statsFileName 调用统计 JSON 文件名。
const statsFileName = "stats.json"

// Store 管理内存实时调用统计、近一年数据裁剪与定时原子落盘。
type Store struct {
	filePath      string
	retentionDays int
	flushInterval time.Duration
	loc           *time.Location
	log           *slog.Logger

	mu    sync.RWMutex
	data  FileData
	dirty bool
}

// NewStore 创建接口调用统计存储器。
func NewStore(dataDir string, retentionDays int, flushInterval time.Duration, loc *time.Location, log *slog.Logger) *Store {
	if retentionDays <= 0 {
		retentionDays = 365
	}
	if flushInterval <= 0 {
		flushInterval = 30 * time.Second
	}
	if loc == nil {
		loc = time.Local
	}
	if log == nil {
		log = slog.Default()
	}

	return &Store{
		filePath:      filepath.Join(filepath.Clean(strings.TrimSpace(dataDir)), statsFileName),
		retentionDays: retentionDays,
		flushInterval: flushInterval,
		loc:           loc,
		log:           log,
		data: FileData{
			Daily: make(map[string]*DailyStats),
		},
	}
}

// Load 启动时加载历史统计数据，文件不存在时自动初始化空统计文件。
func (s *Store) Load() error {
	s.mu.Lock()
	defer s.mu.Unlock()

	raw, err := os.ReadFile(s.filePath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			s.data = FileData{
				UpdatedAt: time.Now().In(s.loc).Format(time.RFC3339),
				Daily:     make(map[string]*DailyStats),
			}
			if writeErr := writeAtomicJSON(s.filePath, s.data); writeErr != nil {
				s.log.Warn("未检测到调用统计文件，自动初始化失败，将在内存中记录统计",
					slog.String("file", s.filePath),
					slog.String("error", writeErr.Error()),
				)
				return nil
			}
			s.log.Info("未检测到调用统计文件，已自动初始化", slog.String("file", s.filePath))
			return nil
		}
		return fmt.Errorf("read stats file %s: %w", s.filePath, err)
	}

	var parsed FileData
	if err := json.Unmarshal(raw, &parsed); err != nil {
		s.log.Error("调用统计文件解析失败，将使用空统计继续运行",
			slog.String("file", s.filePath),
			slog.String("error", err.Error()),
		)
		s.data = FileData{Daily: make(map[string]*DailyStats)}
		return nil
	}
	if parsed.Daily == nil {
		parsed.Daily = make(map[string]*DailyStats)
	}
	for _, day := range parsed.Daily {
		if day != nil && day.Groups == nil {
			day.Groups = make(map[string]int64)
		}
	}

	s.data = parsed
	if pruned := s.pruneLocked(time.Now().In(s.loc)); pruned > 0 {
		s.dirty = true
		s.log.Info("已清理超期历史调用统计数据", slog.Int("pruned_days", pruned), slog.Int("retention_days", s.retentionDays))
	}

	s.log.Info("调用统计数据加载完成",
		slog.String("file", s.filePath),
		slog.Int64("total", s.data.Total),
		slog.Int("days", len(s.data.Daily)),
	)
	return nil
}

// Record 在内存中累加一次成功的图片接口调用计数。
func (s *Store) Record(apiType, group string) {
	dateKey := time.Now().In(s.loc).Format("2006-01-02")

	s.mu.Lock()
	day := s.data.Daily[dateKey]
	if day == nil {
		day = &DailyStats{
			Groups: make(map[string]int64),
		}
		s.data.Daily[dateKey] = day
	}
	if day.Groups == nil {
		day.Groups = make(map[string]int64)
	}

	s.data.Total++
	day.Total++
	switch apiType {
	case APIRandom:
		day.Random++
	case APIToday:
		day.Today++
	}
	if group != "" {
		day.Groups[group]++
	}
	s.dirty = true
	s.mu.Unlock()
}

// Summary 计算今日、近 7 天、近 30 天与历史累计的调用汇总数据。
func (s *Store) Summary(now time.Time) Summary {
	localNow := now.In(s.loc)
	y, m, d := localNow.Date()
	todayStart := time.Date(y, m, d, 0, 0, 0, 0, s.loc)
	todayKey := todayStart.Format("2006-01-02")

	s.mu.RLock()
	defer s.mu.RUnlock()

	res := Summary{
		Total:         s.data.Total,
		Trend7Days:    make([]DayPoint, 0, 7),
		Trend30Days:   make([]DayPoint, 0, 30),
		TodayByGroup:  make(map[string]int64),
		Last30ByGroup: make(map[string]int64),
	}

	if todayStats := s.data.Daily[todayKey]; todayStats != nil {
		res.Today = todayStats.Total
		res.TodayRandom = todayStats.Random
		res.TodayToday = todayStats.Today
		for g, cnt := range todayStats.Groups {
			res.TodayByGroup[g] = cnt
		}
	}

	// 按日期升序构建近 30 天趋势，同时截取近 7 天趋势与累计值
	for offset := 29; offset >= 0; offset-- {
		dayKey := todayStart.AddDate(0, 0, -offset).Format("2006-01-02")
		point := DayPoint{Date: dayKey}
		if st := s.data.Daily[dayKey]; st != nil {
			point.Total = st.Total
			point.Random = st.Random
			point.Today = st.Today
			res.Last30Days += st.Total
			if offset < 7 {
				res.Last7Days += st.Total
			}
			for g, cnt := range st.Groups {
				res.Last30ByGroup[g] += cnt
			}
		}
		res.Trend30Days = append(res.Trend30Days, point)
		if offset < 7 {
			res.Trend7Days = append(res.Trend7Days, point)
		}
	}

	return res
}

// Start 启动后台定时异步刷盘协程，随 ctx 取消自动退出。
func (s *Store) Start(ctx context.Context) {
	s.log.Info("调用统计定时刷盘已启动",
		slog.String("file", s.filePath),
		slog.Duration("flush_interval", s.flushInterval),
		slog.Int("retention_days", s.retentionDays),
	)

	go func() {
		ticker := time.NewTicker(s.flushInterval)
		defer ticker.Stop()

		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if err := s.Flush(); err != nil {
					s.log.Error("调用统计定时刷盘失败", slog.String("error", err.Error()))
				}
			}
		}
	}()
}

// Flush 将内存中的最新统计数据裁剪超期记录后原子落盘。
func (s *Store) Flush() error {
	now := time.Now().In(s.loc)

	s.mu.Lock()
	if s.pruneLocked(now) > 0 {
		s.dirty = true
	}
	if !s.dirty {
		s.mu.Unlock()
		return nil
	}

	snapshot := s.cloneLocked(now)
	s.dirty = false
	s.mu.Unlock()

	if err := writeAtomicJSON(s.filePath, snapshot); err != nil {
		// 写盘失败时恢复脏标记，待下个周期或停机时重试
		s.mu.Lock()
		s.dirty = true
		s.mu.Unlock()
		return fmt.Errorf("flush stats file %s: %w", s.filePath, err)
	}
	return nil
}

// pruneLocked 在持有写锁时裁剪超过保留天数的历史每日记录。
func (s *Store) pruneLocked(now time.Time) int {
	y, m, d := now.Date()
	cutoff := time.Date(y, m, d, 0, 0, 0, 0, s.loc).AddDate(0, 0, -(s.retentionDays - 1))
	cutoffKey := cutoff.Format("2006-01-02")

	pruned := 0
	for dateKey := range s.data.Daily {
		if dateKey < cutoffKey {
			delete(s.data.Daily, dateKey)
			pruned++
		}
	}
	return pruned
}

// cloneLocked 在持有写锁时深拷贝当前统计数据用于无锁落盘。
func (s *Store) cloneLocked(now time.Time) FileData {
	dailyCopy := make(map[string]*DailyStats, len(s.data.Daily))
	for k, v := range s.data.Daily {
		if v == nil {
			continue
		}
		groupsCopy := make(map[string]int64, len(v.Groups))
		for gk, gv := range v.Groups {
			groupsCopy[gk] = gv
		}
		dailyCopy[k] = &DailyStats{
			Total:  v.Total,
			Random: v.Random,
			Today:  v.Today,
			Groups: groupsCopy,
		}
	}
	return FileData{
		Total:     s.data.Total,
		UpdatedAt: now.Format(time.RFC3339),
		Daily:     dailyCopy,
	}
}

// writeAtomicJSON 先写入同目录临时文件并刷盘，再通过重命名原子覆盖目标文件。
func writeAtomicJSON(path string, v any) error {
	payload, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal json: %w", err)
	}
	payload = append(payload, '\n')

	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("ensure dir %s: %w", dir, err)
	}

	tmpFile, err := os.CreateTemp(dir, "."+filepath.Base(path)+".*.tmp")
	if err != nil {
		return fmt.Errorf("create temp file: %w", err)
	}
	tmpPath := tmpFile.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	if _, err := tmpFile.Write(payload); err != nil {
		_ = tmpFile.Close()
		return fmt.Errorf("write temp file: %w", err)
	}
	if err := tmpFile.Sync(); err != nil {
		_ = tmpFile.Close()
		return fmt.Errorf("sync temp file: %w", err)
	}
	if err := tmpFile.Close(); err != nil {
		return fmt.Errorf("close temp file: %w", err)
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return fmt.Errorf("rename temp file to %s: %w", path, err)
	}
	cleanup = false
	return nil
}
