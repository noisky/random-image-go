package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"random-image-go/internal/config"
	"random-image-go/internal/image"
	"random-image-go/internal/server"
	"random-image-go/internal/stats"
)

// main 解析命令行参数并启动服务。
func main() {
	var configPath string
	flag.StringVar(&configPath, "config", "", "optional path to YAML config file (uses built-in defaults if omitted)")
	flag.Parse()

	if err := run(configPath); err != nil {
		fmt.Fprintf(os.Stderr, "server exited with error: %v\n", err)
		os.Exit(1)
	}
}

// run 初始化配置与日志、启动 HTTP 服务并处理优雅停机。
func run(configPath string) error {
	// 1. 加载配置（内置默认值 -> 可选 YAML 文件 -> APP_ 环境变量覆盖）
	cfg, err := config.Load(configPath)
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}

	// 2. 初始化结构化链路日志
	log, closeLog, err := server.NewLogger(cfg.Log)
	if err != nil {
		return fmt.Errorf("init logger: %w", err)
	}
	defer func() {
		_ = closeLog()
	}()

	configAttrs := []any{
		slog.String("config_source", cfg.Source),
	}
	if cfg.ConfigFile != "" {
		configAttrs = append(configAttrs, slog.String("config_file", cfg.ConfigFile))
	}
	configAttrs = append(configAttrs,
		slog.String("addr", cfg.Server.Addr()),
		slog.String("mode", cfg.Server.Mode),
	)
	log.Info("configuration loaded", configAttrs...)

	// 3. 监听系统中断信号，供后台任务与 HTTP 服务统一执行优雅停机
	sigCtx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	// 4. 初始化图片分组仓库、无锁内存快照、防盗链配置与目录级热重载监听
	loc, err := time.LoadLocation(cfg.Image.Timezone)
	if err != nil {
		return fmt.Errorf("load image timezone %s: %w", cfg.Image.Timezone, err)
	}
	imgRepo := image.NewJSONRepository(cfg.Image.DataDir)
	imgStore := image.NewStore(imgRepo, log)
	if err := imgStore.LoadAll(); err != nil {
		return fmt.Errorf("load image data: %w", err)
	}
	if cfg.Image.Watch {
		watcher := image.NewWatcher(imgRepo, imgStore, cfg.Image.WatchDebounce, log)
		if err := watcher.Start(sigCtx); err != nil {
			return fmt.Errorf("start image watcher: %w", err)
		}
	}
	imgSvc := image.NewService(imgStore, loc)

	// 初始化接口调用统计存储并启动定时异步刷盘
	statsStore := stats.NewStore(cfg.Image.DataDir, cfg.Stats.RetentionDays, cfg.Stats.FlushInterval, loc, log)
	if err := statsStore.Load(); err != nil {
		return fmt.Errorf("load stats data: %w", err)
	}
	statsStore.Start(sigCtx)

	// 5. 装配 HTTP 服务并显式配置超时参数
	engine := server.NewEngine(cfg, log, imgSvc, statsStore)
	srv := &http.Server{
		Addr:              cfg.Server.Addr(),
		Handler:           engine,
		ReadHeaderTimeout: cfg.Server.ReadHeaderTimeout,
		ReadTimeout:       cfg.Server.ReadTimeout,
		WriteTimeout:      cfg.Server.WriteTimeout,
		IdleTimeout:       cfg.Server.IdleTimeout,
		MaxHeaderBytes:    1 << 20, // 1MB
	}

	errCh := make(chan error, 1)
	go func() {
		log.Info("http server listening", slog.String("addr", srv.Addr))
		// 忽略正常优雅停机触发的 ErrServerClosed，仅上报异常启动或退出错误
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
	}()

	// 6. 等待异常或优雅停机信号
	select {
	case err := <-errCh:
		log.Error("http server failed", slog.String("error", err.Error()))
		return err
	case <-sigCtx.Done():
		log.Info("shutdown signal received, draining in-flight requests",
			slog.Duration("timeout", cfg.Server.ShutdownTimeout),
		)
	}

	// 在超时窗口内等待在途请求处理完毕并安全关闭连接
	shutdownCtx, cancel := context.WithTimeout(context.Background(), cfg.Server.ShutdownTimeout)
	defer cancel()

	if err := srv.Shutdown(shutdownCtx); err != nil {
		log.Error("graceful shutdown failed", slog.String("error", err.Error()))
		_ = statsStore.Flush()
		return fmt.Errorf("http server shutdown: %w", err)
	}

	// 停机前将内存中尚未落盘的统计数据强制写入磁盘
	if err := statsStore.Flush(); err != nil {
		log.Error("调用统计停机刷盘失败", slog.String("error", err.Error()))
	} else {
		log.Info("调用统计数据已落盘保存")
	}

	log.Info("http server stopped cleanly")
	return nil
}
