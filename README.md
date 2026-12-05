# random-image-go

使用 Go 编写的随机图片 API 服务。

![首页预览](docs/images/random-image-go-screenshot.png)

## 核心特性

- **随机 / 每日两套接口**：`/random/:group` 每次随机出图，`/today/:group` 每天固定一张、0 点自动换图。
- **按分组存 JSON**：一个分组一个 `.json` 文件，想加新分组直接丢个文件进 `data/groups/` 就行。
- **改文件免重启**：增删改 JSON 自动生效；手误改坏文件也不会把服务搞挂，会自动保底用旧数据。
- **自带防盗链**：支持域名白名单、空 Referer 开关、指定分组放行，被拒可返回 403 或跳提示图。
- **调用统计**：按天记录有效调用存到 `data/stats.json`，保留近 1 年明细，定时落盘且停机不丢数据。
- **内置状态首页**：打开 `/` 就能预览图片、查接口文档，查看今日 / 近 7 天 / 30 天 / 累计调用和趋势图（每 30 秒自动刷新）。
- **302 和 JSON 都支持**：默认直接 302 跳转（放 `<img>` 里就能用），加 `?format=json` 拿链接地址。
- **零配置开跑**：不写配置文件也能直接启动，需要定制时支持 YAML 和 `APP_` 环境变量。

## 快速开始

不需要配置文件，直接启动即可（默认监听 `0.0.0.0:8080`）：

```bash
go run ./cmd/server
```

首次启动会自动创建 `data/`、`data/groups/`、`data/referer.json` 和 `data/stats.json`，浏览器打开 `http://127.0.0.1:8080/` 即可查看首页。

如需指定配置文件或用环境变量覆盖：

```bash
# 指定配置文件
go run ./cmd/server -config config.yaml

# 环境变量覆盖（APP_ 前缀）
APP_SERVER_PORT=9090 APP_LOG_LEVEL=debug go run ./cmd/server
```

## 数据文件怎么写

### 1. 图片分组：`data/groups/<分组名>.json`

例如创建 `data/groups/blog-pc.json`，对应的接口就是 `/random/blog-pc` 和 `/today/blog-pc`。

`items` 是对象数组，只有 `url` 必填，其他字段都可选（`enabled` 不写默认启用）：

```json
{
  "name": "博客 PC 端图片",
  "enabled": true,
  "items": [
    {
      "id": "img_001",
      "url": "https://img.example.com/pc/1.jpg",
      "title": "雪山",
      "enabled": true
    },
    {
      "url": "https://img.example.com/pc/2.jpg"
    }
  ]
}
```

### 2. 防盗链：`data/referer.json`

首次启动会自动生成默认文件（默认关闭防盗链）：

```json
{
  "enabled": false,
  "allow_empty": true,
  "allow_domains": [
    "example.com"
  ],
  "exclude_groups": [
    "public"
  ],
  "deny_redirect_url": ""
}
```

- `enabled`：是否开启防盗链。
- `allow_empty`：是否允许没有 `Referer` 的直接访问。
- `allow_domains`：白名单域名，填 `example.com` 会同时放行 `example.com` 和 `*.example.com`。
- `exclude_groups`：不检查防盗链的分组名。
- `deny_redirect_url`：被拒绝时跳转的提示图地址；留空则直接返回 `403` JSON。

### 3. 调用统计：`data/stats.json`

程序自动维护，无需手动编辑。请求在内存中实时计数，每 30 秒自动落盘（停机前也会强制刷盘），自动清理超过 365 天的历史明细，同时保留上线以来的累计总数。

## 接口说明

| 接口 | 说明 |
| :--- | :--- |
| `GET /` | 内置首页（实时图片预览、运行状态、调用统计与接口文档） |
| `GET /random/:group` | 随机图片，默认 302 跳转（支持 `HEAD` 和 `?format=json`） |
| `GET /today/:group` | 每日图片，默认 302 跳转并缓存至次日 0 点（支持 `HEAD` 和 `?format=json`） |
| `GET /api/stats` | 服务运行状态、分组概览与今日 / 近 7 天 / 30 天 / 累计统计 JSON |
| `GET /healthz` | 服务健康检查 |

`?format=json` 返回示例：

```json
{
  "group": "blog-pc",
  "url": "https://img.example.com/pc/1.jpg",
  "date": "2026-12-05",
  "request_id": "06a194bcd3534da7ae69bbfbe0bafbc6"
}
```

## 常用命令与部署

```bash
make run                # 本地运行
make build              # 编译当前平台二进制到 bin/random-image-go
make build-linux        # 交叉编译 Linux amd64 二进制
make build-linux-arm64  # 交叉编译 Linux arm64 二进制
make docker-up          # 使用 Docker Compose 启动
```

Windows PowerShell（无 `make` 时直接编译 Linux 二进制）：

```powershell
# Linux amd64
$env:CGO_ENABLED="0"; $env:GOOS="linux"; $env:GOARCH="amd64"
go build -trimpath -ldflags="-s -w" -o bin/random-image-go ./cmd/server
Remove-Item Env:CGO_ENABLED, Env:GOOS, Env:GOARCH

# Linux arm64
$env:CGO_ENABLED="0"; $env:GOOS="linux"; $env:GOARCH="arm64"
go build -trimpath -ldflags="-s -w" -o bin/random-image-go ./cmd/server
Remove-Item Env:CGO_ENABLED, Env:GOOS, Env:GOARCH
```

- 完整配置项见 [config.example.yaml](config.example.yaml)。
- Docker 部署时 [docker-compose.yaml](docker-compose.yaml) 会把本地 `./data` 挂载到容器 `/app/data`，直接在宿主机改 JSON 就能热更新。

## 开源协议

[MIT License](LICENSE)
