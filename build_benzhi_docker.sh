#!/bin/bash
# 构建评测专用镜像（使用 benzhi.Dockerfile，避开项目自带 Dockerfile）。
# 用法：
#   ./build_benzhi_docker.sh <镜像名> [目标平台]
# 例：
#   ./build_benzhi_docker.sh pet-boarding            # 默认 linux/amd64
#   ./build_benzhi_docker.sh pet-boarding linux/arm64
set -e

IMAGE_NAME=${1:-my-project}
DOCKER_PLATFORM=${2:-linux/amd64}

docker build --platform "$DOCKER_PLATFORM" -f benzhi.Dockerfile -t "$IMAGE_NAME" .

echo ""
echo "✅ Docker image '$IMAGE_NAME' built successfully! (platform: $DOCKER_PLATFORM)"
echo ""
echo "📋 Next steps (for testing):"
echo "  • Interactive shell：docker run -it $IMAGE_NAME:latest"
echo "  • In container: go build ./...   # 编译"
echo "  • In container: go test ./...    # 测试"
echo "  • In container: PORT=8116 DB_PATH=/tmp/p.db go run .   # 启动服务"
echo ""
