# benzhi.Dockerfile — 评测专用打包 Dockerfile（保留完整 Go 工具链）
# 依据《Go 项目打包规范》：基于官方多架构 golang 镜像，容器内保留 go 命令，
# 构建时预下载依赖（离线可编译/测试），不复制本机二进制，支持 arm64 与 amd64。
FROM golang:1.25

# 防止在离线/受限环境中触发工具链自动下载。
ENV GOTOOLCHAIN=local

WORKDIR /app

# 先复制依赖描述并预下载，利用 Docker 缓存，保证容器内离线可用。
COPY go.mod go.sum ./
RUN go mod download

# 复制全部项目源码。
COPY . .

# 预编译一次，把编译缓存留在镜像里（不影响源码，评测模型仍可自由修改）。
RUN go build ./...

# 容器启动后进入 shell，方便评测时改代码、编译、跑测试。
CMD ["bash"]
