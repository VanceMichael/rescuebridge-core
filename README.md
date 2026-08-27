# RescueBridge

RescueBridge 是面向灾害现场的应急通信保障协同服务，用于登记通信事件、编排现场队伍、预约站点资源、接收进度回报并在恢复后闭环审计。服务采用 Go、SQLite 真实关系数据库和版本化迁移，提供可撤销会话、角色鉴权、幂等写入、乐观并发控制及可恢复后台任务。

## 环境

- Go 1.26.1
- Docker 29 或兼容 OCI 引擎
- macOS、Linux 或 Windows（建议使用 Linux 容器运行）

复制 `.env.example` 为 `.env` 后按需调整。默认启动会创建本地 `rescuebridge.db`，并写入演示账号：`coordinator@rescuebridge.local / Coordinate!2026`、`fieldlead@rescuebridge.local / FieldLead!2026`、`auditor@rescuebridge.local / AuditorView!2026`。

## 构建与运行

```bash
go mod download
go build ./...
go run ./cmd/server
```

存活检查为 `GET /healthz`，就绪检查为 `GET /readyz`。登录接口为 `POST /v1/auth/login`，后续请求通过 `Authorization: Bearer <token>` 认证。

## 测试

```bash
go test ./... -count=1
go test -race ./... -count=1
go vet ./...
```

## Docker

```bash
docker build --platform linux/amd64 -t rescuebridge:amd64 .
docker run --rm -p 8080:8080 -e RESCUEBRIDGE_DB_PATH=/data/rescuebridge.db -v "$PWD/data:/data" rescuebridge:amd64
```
