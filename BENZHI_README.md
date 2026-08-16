# BENZHI_README — 评测说明

本文件依据《Go 项目打包规范》编写，说明本项目的用途以及在容器内的标准构建/运行/测试命令。

## 项目简介

宠物寄养预约管理服务（纯后端 API）。使用 Go + SQLite（无 CGO 的 `modernc.org/sqlite` 驱动）实现，固定监听 `8116` 端口，提供客户、宠物、房型、房位、预约单、护理记录的 RESTful 接口，含确认/入住/离店/取消的事务化流程、审计日志与统计接口，首次启动自动建表并写入房型示例数据。

- 生产多阶段镜像：`Dockerfile`（alpine 运行时，支持 linux/amd64 与 linux/arm64）。
- 评测专用镜像：`benzhi.Dockerfile`（基于 `golang:1.25`，保留完整 Go 工具链）。

## 容器内标准命令

进入容器后执行：

```bash
go build ./...          # 编译
go test ./...           # 测试
PORT=8116 DB_PATH=/tmp/petboarding.db go run .   # 启动服务（监听 8116）
```

启动后可用 `curl http://localhost:8116/healthz` 验证；接口与示例见 `README.md`。

## 构建与运行镜像

```bash
chmod +x build_benzhi_docker.sh
./build_benzhi_docker.sh pet-boarding linux/amd64
# ./build_benzhi_docker.sh pet-boarding linux/arm64

docker run -it pet-boarding:latest
```

脚本使用 `-f benzhi.Dockerfile`，避开项目自带的生产 `Dockerfile`。两种架构都需分别构建并进容器验证一次 `go build ./...`。

## 多架构支持

- 基础镜像 `golang:1.25` 为官方多架构镜像，arm64 / amd64 均可。
- 不在 Dockerfile 中写死 CPU 架构，不 COPY 本机预编译二进制，所有编译在 `RUN` 中按目标架构完成。
- 依赖在构建阶段 `go mod download` 预下载，容器内离线即可编译/测试。
