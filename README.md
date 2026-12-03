# random-image-go

基于 Go + Gin 构建的轻量级随机图片服务（当前为通用基础骨架阶段，业务接口持续完善中）。

## 当前基础能力

- **开箱即用的配置系统**：支持「内置默认值 → 可选 YAML 文件（`-config` 或同目录 `config.yaml`）→ `APP_` 环境变量」三级配置加载与启动校验。
- **结构化链路日志**：基于 `slog` 与 `lumberjack`，支持 `json` / `text` 格式、`stdout` / `file` / `both` 输出、日志自动轮转及 `request_id` 上下文透传。
- **HTTP 中间件体系**：内置 `X-Request-ID` 生成与透传、分级访问日志、Panic 安全恢复、可配置 CORS 跨域及统一 JSON 错误响应。
- **基础探活与优雅停机**：内置 `GET /healthz` 健康检查接口，支持监听 `SIGINT` / `SIGTERM` 信号并等待在途请求完成。
- **容器化部署模板**：提供极简 Alpine 静态二进制 `Dockerfile` 与 `docker-compose.yaml`。

## 目录结构

```text
random-image-go/
├── cmd/
│   └── server/
│       └── main.go              # 服务入口与优雅停机
├── internal/
│   ├── config/
│   │   └── config.go            # 全局配置定义、加载与校验
│   └── server/
│       ├── logger.go            # 结构化日志与轮转封装
│       ├── middleware.go        # RequestID / 日志 / 恢复 / CORS 中间件
│       └── server.go            # Gin 引擎装配与 /healthz 路由
├── config.example.yaml          # 配置文件示例
├── docker-compose.yaml          # Docker Compose 编排模板
├── Dockerfile                   # 静态二进制运行镜像模板
├── Makefile                     # 常用构建与运行命令
├── go.mod
└── go.sum
```

## 快速开始

### 1. 本地运行

无需任何配置文件即可使用内置默认值启动（默认监听 `0.0.0.0:8080`）：

```bash
go run ./cmd/server
```

指定配置文件或通过环境变量覆盖配置：

```bash
# 指定配置文件启动
go run ./cmd/server -config config.yaml

# 使用环境变量覆盖配置（示例）
APP_SERVER_PORT=9090 APP_LOG_LEVEL=debug go run ./cmd/server
```

### 2. 健康检查探活

```bash
curl http://127.0.0.1:8080/healthz
```

示例响应：

```json
{
  "request_id": "7149214a1e62450c9850acebfeab86f0",
  "service": "random-image-go",
  "status": "up",
  "time": "2026-12-04T00:24:41+08:00",
  "version": "0.1.0"
}
```

### 3. 常用构建命令

项目提供了 `Makefile` 快捷命令：

```bash
make run                # 直接运行服务
make build              # 编译当前平台二进制到 bin/random-image-go
make build-linux        # 交叉编译 Linux amd64 静态二进制
make build-linux-arm64  # 交叉编译 Linux arm64 静态二进制
make tidy               # 整理 Go 模块依赖
```

## 配置与部署

- 完整配置项说明与默认值请参考 [config.example.yaml](config.example.yaml)。
- 如需使用 Docker 部署，可先执行 `make build-linux` 生成静态二进制产物，再运行 `make docker-up`（详见 [Dockerfile](Dockerfile) 与 [docker-compose.yaml](docker-compose.yaml)）。

## 开源协议

基于 [MIT License](LICENSE) 开源。
