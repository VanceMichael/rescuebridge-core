# BENZHI_README

这是一个 Go 后端服务，用于协调灾害现场的应急通信事件、保障队伍、通信站点、派遣任务、现场回报与恢复审计。

## 环境要求

- Docker 29 或兼容的 OCI 容器引擎
- 可构建并运行 `linux/amd64` 或 `linux/arm64` 容器的宿主机
- Go 1.26.1 工具链已包含在 `benzhi.Dockerfile` 镜像中，宿主机无需另行安装 Go

## 标准构建、运行和测试命令

进入容器后执行：

```bash
# 编译
cd '/app' && GOTOOLCHAIN=local go build ./...

# 启动
cd '/app' && GOTOOLCHAIN=local go run ./cmd/server

# 测试
cd '/app' && GOTOOLCHAIN=local go test ./...
```

## Docker 构建和进入容器

```bash
chmod +x build_benzhi_docker.sh
./build_benzhi_docker.sh benzhi-task-rescuebridge-amd64 linux/amd64
./build_benzhi_docker.sh benzhi-task-rescuebridge-arm64 linux/arm64
docker run -it benzhi-task-rescuebridge-amd64:latest
docker run -it --platform linux/arm64 benzhi-task-rescuebridge-arm64:latest
```
