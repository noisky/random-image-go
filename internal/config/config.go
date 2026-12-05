package config

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/spf13/viper"
)

const (
	// DefaultHealthPath 固定健康检查路径。
	DefaultHealthPath = "/healthz"
	// defaultConfigFile 默认自动探测的本地配置文件名。
	defaultConfigFile = "config.yaml"
)

// Config 应用全局强类型配置。
type Config struct {
	App        AppConfig    `mapstructure:"app"`
	Server     ServerConfig `mapstructure:"server"`
	Log        LogConfig    `mapstructure:"log"`
	CORS       CORSConfig   `mapstructure:"cors"`
	Image      ImageConfig  `mapstructure:"image"`
	Stats      StatsConfig  `mapstructure:"stats"`
	Source     string       `mapstructure:"-"` // 配置来源：default | file
	ConfigFile string       `mapstructure:"-"` // 实际加载的外部配置文件路径
}

// AppConfig 应用基础信息配置。
type AppConfig struct {
	Name    string `mapstructure:"name"`
	Version string `mapstructure:"version"`
}

// ServerConfig HTTP 服务运行参数配置。
type ServerConfig struct {
	Host              string        `mapstructure:"host"`
	Port              int           `mapstructure:"port"`
	Mode              string        `mapstructure:"mode"`
	ReadHeaderTimeout time.Duration `mapstructure:"read_header_timeout"`
	ReadTimeout       time.Duration `mapstructure:"read_timeout"`
	WriteTimeout      time.Duration `mapstructure:"write_timeout"`
	IdleTimeout       time.Duration `mapstructure:"idle_timeout"`
	ShutdownTimeout   time.Duration `mapstructure:"shutdown_timeout"`
}

// Addr 返回服务监听地址。
func (s ServerConfig) Addr() string {
	return fmt.Sprintf("%s:%d", s.Host, s.Port)
}

// LogConfig 日志级别、格式与轮转配置。
type LogConfig struct {
	Level      string `mapstructure:"level"`
	Format     string `mapstructure:"format"`
	AddSource  bool   `mapstructure:"add_source"`
	Output     string `mapstructure:"output"` // stdout | file | both
	FilePath   string `mapstructure:"file_path"`
	MaxSizeMB  int    `mapstructure:"max_size_mb"`
	MaxBackups int    `mapstructure:"max_backups"`
	MaxAgeDays int    `mapstructure:"max_age_days"`
	Compress   bool   `mapstructure:"compress"`
}

// CORSConfig 跨域资源共享策略配置。
type CORSConfig struct {
	AllowOrigins  []string `mapstructure:"allow_origins"`
	AllowMethods  []string `mapstructure:"allow_methods"`
	AllowHeaders  []string `mapstructure:"allow_headers"`
	ExposeHeaders []string `mapstructure:"expose_headers"`
	MaxAgeSeconds int      `mapstructure:"max_age_seconds"`
}

// ImageConfig 图片数据存储、热重载与时区配置。
type ImageConfig struct {
	DataDir       string        `mapstructure:"data_dir"`
	Watch         bool          `mapstructure:"watch"`
	WatchDebounce time.Duration `mapstructure:"watch_debounce"`
	Timezone      string        `mapstructure:"timezone"`
}

// StatsConfig 接口调用统计落盘与保留策略配置。
type StatsConfig struct {
	FlushInterval time.Duration `mapstructure:"flush_interval"`
	RetentionDays int           `mapstructure:"retention_days"`
}

// Default 返回开箱即用的内置默认配置。
func Default() *Config {
	return &Config{
		App: AppConfig{
			Name:    "random-image-go",
			Version: "1.0.0",
		},
		Server: ServerConfig{
			Host:              "0.0.0.0",
			Port:              8080,
			Mode:              "release",
			ReadHeaderTimeout: 5 * time.Second,
			ReadTimeout:       15 * time.Second,
			WriteTimeout:      30 * time.Second,
			IdleTimeout:       60 * time.Second,
			ShutdownTimeout:   10 * time.Second,
		},
		Log: LogConfig{
			Level:      "info",
			Format:     "json",
			AddSource:  false,
			Output:     "stdout",
			FilePath:   "logs/app.log",
			MaxSizeMB:  100,
			MaxBackups: 7,
			MaxAgeDays: 30,
			Compress:   true,
		},
		CORS: CORSConfig{
			AllowOrigins:  []string{"*"},
			AllowMethods:  []string{"GET", "OPTIONS"},
			AllowHeaders:  []string{"Origin", "Content-Type", "Accept", "X-Request-ID"},
			ExposeHeaders: []string{"X-Request-ID"},
			MaxAgeSeconds: 86400,
		},
		Image: ImageConfig{
			DataDir:       "data",
			Watch:         true,
			WatchDebounce: 300 * time.Millisecond,
			Timezone:      "Asia/Shanghai",
		},
		Stats: StatsConfig{
			FlushInterval: 30 * time.Second,
			RetentionDays: 365,
		},
	}
}

// Load 加载配置，未提供配置文件时直接使用内置默认值并支持 APP_ 环境变量覆盖。
func Load(configPath string) (*Config, error) {
	def := Default()
	v := viper.New()
	applyDefaults(v, def)

	// 启用 APP_ 前缀环境变量覆盖，并将配置路径中的 "." 映射为 "_"
	v.SetEnvPrefix("APP")
	v.SetEnvKeyReplacer(strings.NewReplacer(".", "_"))
	v.AutomaticEnv()

	configSource := "default"
	loadedFile := ""

	// 优先读取显式传入的 -config 文件，其次自动探测同目录 config.yaml
	configPath = strings.TrimSpace(configPath)
	if configPath != "" {
		v.SetConfigFile(configPath)
		if err := v.ReadInConfig(); err != nil {
			return nil, fmt.Errorf("read config %s: %w", configPath, err)
		}
		configSource = "file"
		loadedFile = v.ConfigFileUsed()
	} else if _, err := os.Stat(defaultConfigFile); err == nil {
		v.SetConfigFile(defaultConfigFile)
		if err := v.ReadInConfig(); err != nil {
			return nil, fmt.Errorf("read %s: %w", defaultConfigFile, err)
		}
		configSource = "file"
		loadedFile = v.ConfigFileUsed()
	}

	var cfg Config
	if err := v.Unmarshal(&cfg); err != nil {
		return nil, fmt.Errorf("unmarshal config: %w", err)
	}
	cfg.Source = configSource
	cfg.ConfigFile = loadedFile

	// 支持通过逗号分隔的环境变量覆盖切片配置（如 APP_CORS_ALLOW_ORIGINS=https://a.com,https://b.com）
	applyCommaEnvSlice("APP_CORS_ALLOW_ORIGINS", &cfg.CORS.AllowOrigins)

	if err := cfg.Validate(); err != nil {
		return nil, fmt.Errorf("validate config: %w", err)
	}
	return &cfg, nil
}

// Validate 校验配置合法性并在启动阶段快速失败。
func (c *Config) Validate() error {
	if strings.TrimSpace(c.App.Name) == "" {
		return errors.New("app.name is required")
	}
	if c.Server.Port <= 0 || c.Server.Port > 65535 {
		return fmt.Errorf("server.port must be between 1 and 65535, got %d", c.Server.Port)
	}
	switch c.Server.Mode {
	case "debug", "release", "test":
	default:
		return fmt.Errorf("invalid server.mode %q (expected debug|release|test)", c.Server.Mode)
	}
	if c.Server.ShutdownTimeout <= 0 {
		return errors.New("server.shutdown_timeout must be positive")
	}
	switch strings.ToLower(c.Log.Level) {
	case "debug", "info", "warn", "error":
	default:
		return fmt.Errorf("invalid log.level %q (expected debug|info|warn|error)", c.Log.Level)
	}
	switch strings.ToLower(c.Log.Format) {
	case "text", "json":
	default:
		return fmt.Errorf("invalid log.format %q (expected text|json)", c.Log.Format)
	}
	switch strings.ToLower(c.Log.Output) {
	case "stdout", "file", "both":
	default:
		return fmt.Errorf("invalid log.output %q (expected stdout|file|both)", c.Log.Output)
	}
	if strings.TrimSpace(c.Image.DataDir) == "" {
		return errors.New("image.data_dir is required")
	}
	if c.Image.Watch && c.Image.WatchDebounce <= 0 {
		return errors.New("image.watch_debounce must be positive when image.watch is enabled")
	}
	if strings.TrimSpace(c.Image.Timezone) == "" {
		return errors.New("image.timezone is required")
	}
	if _, err := time.LoadLocation(c.Image.Timezone); err != nil {
		return fmt.Errorf("invalid image.timezone %q: %w", c.Image.Timezone, err)
	}
	if c.Stats.FlushInterval <= 0 {
		return errors.New("stats.flush_interval must be positive")
	}
	if c.Stats.RetentionDays <= 0 {
		return errors.New("stats.retention_days must be positive")
	}
	return nil
}

// applyDefaults 将内置默认值显式注册到 Viper，确保无配置文件时环境变量也能生效。
func applyDefaults(v *viper.Viper, def *Config) {
	v.SetDefault("app.name", def.App.Name)
	v.SetDefault("app.version", def.App.Version)

	v.SetDefault("server.host", def.Server.Host)
	v.SetDefault("server.port", def.Server.Port)
	v.SetDefault("server.mode", def.Server.Mode)
	v.SetDefault("server.read_header_timeout", def.Server.ReadHeaderTimeout)
	v.SetDefault("server.read_timeout", def.Server.ReadTimeout)
	v.SetDefault("server.write_timeout", def.Server.WriteTimeout)
	v.SetDefault("server.idle_timeout", def.Server.IdleTimeout)
	v.SetDefault("server.shutdown_timeout", def.Server.ShutdownTimeout)

	v.SetDefault("log.level", def.Log.Level)
	v.SetDefault("log.format", def.Log.Format)
	v.SetDefault("log.add_source", def.Log.AddSource)
	v.SetDefault("log.output", def.Log.Output)
	v.SetDefault("log.file_path", def.Log.FilePath)
	v.SetDefault("log.max_size_mb", def.Log.MaxSizeMB)
	v.SetDefault("log.max_backups", def.Log.MaxBackups)
	v.SetDefault("log.max_age_days", def.Log.MaxAgeDays)
	v.SetDefault("log.compress", def.Log.Compress)

	v.SetDefault("cors.allow_origins", def.CORS.AllowOrigins)
	v.SetDefault("cors.allow_methods", def.CORS.AllowMethods)
	v.SetDefault("cors.allow_headers", def.CORS.AllowHeaders)
	v.SetDefault("cors.expose_headers", def.CORS.ExposeHeaders)
	v.SetDefault("cors.max_age_seconds", def.CORS.MaxAgeSeconds)

	v.SetDefault("image.data_dir", def.Image.DataDir)
	v.SetDefault("image.watch", def.Image.Watch)
	v.SetDefault("image.watch_debounce", def.Image.WatchDebounce)
	v.SetDefault("image.timezone", def.Image.Timezone)

	v.SetDefault("stats.flush_interval", def.Stats.FlushInterval)
	v.SetDefault("stats.retention_days", def.Stats.RetentionDays)
}

// applyCommaEnvSlice 读取逗号分隔的环境变量覆盖字符串切片字段。
func applyCommaEnvSlice(envKey string, target *[]string) {
	raw, ok := os.LookupEnv(envKey)
	if !ok {
		return
	}
	parts := strings.Split(raw, ",")
	res := make([]string, 0, len(parts))
	for _, p := range parts {
		if trimmed := strings.TrimSpace(p); trimmed != "" {
			res = append(res, trimmed)
		}
	}
	*target = res
}
