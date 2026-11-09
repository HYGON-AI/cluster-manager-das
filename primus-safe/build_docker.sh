set -Eeuo pipefail

ROOT=/path/to/code/primus-safe
TAG=rdma-multi-20260817-v1

cd "$ROOT"

docker build \
  --build-arg GO_VERSION=1.25.5 \
  --build-arg GOPROXY=https://goproxy.cn,direct \
  -f SaFE/apiserver/installer/Dockerfile \
  -t primus-safe/apiserver:$TAG .

docker build \
  --build-arg GO_VERSION=1.25.5 \
  --build-arg GOPROXY=https://goproxy.cn,direct \
  -f SaFE/job-manager/installer/Dockerfile \
  -t primus-safe/job-manager:$TAG .

docker build \
  --build-arg GO_VERSION=1.25.5 \
  --build-arg GOPROXY=https://goproxy.cn,direct \
  -f SaFE/resource-manager/installer/Dockerfile \
  -t primus-safe/resource-manager:$TAG .

docker build \
  --build-arg GO_VERSION=1.25.5 \
  --build-arg GOPROXY=https://goproxy.cn,direct \
  -f SaFE/webhooks/installer/Dockerfile \
  -t primus-safe/webhooks:$TAG .

docker build \
  --build-arg GO_VERSION=1.25.5 \
  -f Web/Dockerfile \
  -t primus-safe/safe-web:$TAG \
  Web
