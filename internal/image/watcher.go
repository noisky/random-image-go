package image

import (
	"context"
	"fmt"
	"log/slog"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/fsnotify/fsnotify"
)

const (
	// watchTargetReferer 标识防盗链配置文件变更目标。
	watchTargetReferer = "referer"
	// watchTargetGroupPrefix 标识图片分组文件变更目标前缀。
	watchTargetGroupPrefix = "group:"
)

// Watcher 基于目录级 fsnotify 的 JSON 配置热重载监听器。
type Watcher struct {
	repo     Repository
	store    *Store
	debounce time.Duration
	log      *slog.Logger
}

// NewWatcher 创建目录级热重载监听器。
func NewWatcher(repo Repository, store *Store, debounce time.Duration, log *slog.Logger) *Watcher {
	if debounce <= 0 {
		debounce = 300 * time.Millisecond
	}
	if log == nil {
		log = slog.Default()
	}
	return &Watcher{
		repo:     repo,
		store:    store,
		debounce: debounce,
		log:      log,
	}
}

// Start 启动目录监听并阻塞至初始化完成，实际事件循环在后台协程运行并随 ctx 优雅退出。
func (w *Watcher) Start(ctx context.Context) error {
	fsw, err := fsnotify.NewWatcher()
	if err != nil {
		return fmt.Errorf("create fsnotify watcher: %w", err)
	}

	dataDir := filepath.Clean(w.repo.DataDir())
	groupsDir := filepath.Clean(w.repo.GroupsDir())

	// 仅监听目录本身，避免编辑器或后台原子 Rename 覆盖文件后监听失效
	if err := fsw.Add(dataDir); err != nil {
		_ = fsw.Close()
		return fmt.Errorf("watch data dir %s: %w", dataDir, err)
	}
	if err := fsw.Add(groupsDir); err != nil {
		_ = fsw.Close()
		return fmt.Errorf("watch groups dir %s: %w", groupsDir, err)
	}

	w.log.Info("数据目录热重载监听已启动",
		slog.String("data_dir", dataDir),
		slog.String("groups_dir", groupsDir),
		slog.Duration("debounce", w.debounce),
	)

	go w.loop(ctx, fsw, dataDir, groupsDir)
	return nil
}

// loop 聚合目录变更事件并在防抖窗口到期后触发增量重载。
func (w *Watcher) loop(ctx context.Context, fsw *fsnotify.Watcher, dataDir, groupsDir string) {
	defer func() {
		_ = fsw.Close()
		w.log.Info("数据目录热重载监听已停止")
	}()

	pending := make(map[string]struct{})
	timer := time.NewTimer(w.debounce)
	if !timer.Stop() {
		select {
		case <-timer.C:
		default:
		}
	}
	timerActive := false

	for {
		select {
		case <-ctx.Done():
			if timerActive {
				timer.Stop()
			}
			return

		case err, ok := <-fsw.Errors:
			if !ok {
				return
			}
			w.log.Warn("文件热重载监听发生错误", slog.String("error", err.Error()))

		case ev, ok := <-fsw.Events:
			if !ok {
				return
			}
			target, matched := w.resolveTarget(ev, dataDir, groupsDir)
			if !matched {
				continue
			}

			pending[target] = struct{}{}
			if timerActive {
				if !timer.Stop() {
					select {
					case <-timer.C:
					default:
					}
				}
			}
			timer.Reset(w.debounce)
			timerActive = true

		case <-timer.C:
			timerActive = false
			for target := range pending {
				delete(pending, target)
				w.dispatchReload(target)
			}
		}
	}
}

// resolveTarget 按目录与文件名过滤有效 JSON 变更事件，忽略隐藏文件与 .tmp 临时文件。
func (w *Watcher) resolveTarget(ev fsnotify.Event, dataDir, groupsDir string) (string, bool) {
	const relevantOps = fsnotify.Create | fsnotify.Write | fsnotify.Rename | fsnotify.Remove
	if ev.Op&relevantOps == 0 {
		return "", false
	}

	cleanPath := filepath.Clean(ev.Name)
	base := filepath.Base(cleanPath)
	lowerBase := strings.ToLower(base)
	if strings.HasPrefix(base, ".") || strings.HasSuffix(lowerBase, ".tmp") || !strings.HasSuffix(base, ".json") {
		return "", false
	}

	parentDir := filepath.Clean(filepath.Dir(cleanPath))
	if sameDirPath(parentDir, dataDir) && base == refererFileName {
		return watchTargetReferer, true
	}
	if sameDirPath(parentDir, groupsDir) {
		group := strings.TrimSuffix(base, ".json")
		if IsValidGroupName(group) {
			return watchTargetGroupPrefix + group, true
		}
	}
	return "", false
}

// dispatchReload 将去抖后的变更目标分发到 Store 执行对应增量重载。
func (w *Watcher) dispatchReload(target string) {
	if target == watchTargetReferer {
		w.store.ReloadReferer()
		return
	}
	if strings.HasPrefix(target, watchTargetGroupPrefix) {
		group := strings.TrimPrefix(target, watchTargetGroupPrefix)
		w.store.ReloadGroup(group)
	}
}

// sameDirPath 判断两个目录路径是否等价（在 Windows 下忽略大小写差异）。
func sameDirPath(a, b string) bool {
	if runtime.GOOS == "windows" {
		return strings.EqualFold(filepath.Clean(a), filepath.Clean(b))
	}
	return filepath.Clean(a) == filepath.Clean(b)
}
