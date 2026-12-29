# SaFE 自定义 kube-scheduler

从 `primus-safe/` 根目录开始。使用 `Scheduler-Plugins/Dockerfile.scheduler` 编译调度器，并打进 Distroless。需要 Docker、Go 1.25.5 基础镜像和可访问的 Go 依赖源。

```bash
IMAGE="primus-safe-kube-scheduler:v1.0.0"
docker build --build-arg RELEASE_VERSION=v1.0.0 \
  -f Scheduler-Plugins/Dockerfile.scheduler -t "$IMAGE" Scheduler-Plugins
docker run --rm "$IMAGE" --version
docker image inspect "$IMAGE" --format '{{.Id}} {{.Architecture}}'
```

安装时使用 `SCHEDULER_IMAGE`。配套 controller 沿用安装配置里的 `SCHEDULER_CONTROLLER_IMAGE`，默认是 `registry.k8s.io/scheduler-plugins/controller:v0.31.8`，可以按[外部镜像](external-images.md)的方法取包。已有集群升级后，用一条明确选择 SaFE 调度器的测试任务检查调度是否正常。
