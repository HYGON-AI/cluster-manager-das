# SaFE 自定义 kube-scheduler

从 `primus-safe/` 根目录开始。当前源码带 `Scheduler-Plugins/` 的 Go 代码，`hack/build-images.sh` 引用的 `build/scheduler/Dockerfile` 随这个版本缺失。下面直接用同一份 Go 代码编译，再打进 Distroless。需要 Docker、Go 1.25.5 基础镜像和可访问的 Go 依赖源。

```bash
TAG="$(date +%Y%m%d-%H%M%S)"
IMAGE="primussafe/kube-scheduler:$TAG"
docker build --build-arg GOPROXY=https://goproxy.cn,direct \
  -t "$IMAGE" -f - Scheduler-Plugins <<'EOF'
FROM golang:1.25.5 AS builder
ARG GOPROXY
ENV CGO_ENABLED=0 GOWORK=off GOPROXY=$GOPROXY
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN go build -trimpath -o /kube-scheduler ./cmd/scheduler/main.go
FROM gcr.io/distroless/static:nonroot
COPY --from=builder /kube-scheduler /bin/kube-scheduler
ENTRYPOINT ["/bin/kube-scheduler"]
EOF
docker run --rm "$IMAGE" --version
docker image inspect "$IMAGE" --format '{{.Id}} {{.Architecture}}'
```

安装时使用 `SCHEDULER_IMAGE`。配套 controller 沿用安装配置里的 `SCHEDULER_CONTROLLER_IMAGE`，默认是 `registry.k8s.io/scheduler-plugins/controller:v0.31.8`，可以按[外部镜像](external-images.md)的方法取包。已有集群升级后，用一条明确选择 SaFE 调度器的测试任务检查调度是否正常。
