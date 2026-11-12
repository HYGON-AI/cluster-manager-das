# job-manager

从 `primus-safe/` 根目录开始。 改了任务调度、RayJob/PyTorchJob 下发或重试逻辑，就构建这个镜像。

Dockerfile 会复制整棵 `SaFE/`，因为几个 Go 模块共用工作区。构建机需要能取到 Go 1.25.5、Ubuntu 22.04、Go 依赖和 Ubuntu 软件包。

```bash
TAG="$(date +%Y%m%d-%H%M%S)"
IMAGE="primus-safe/job-manager:$TAG"
docker build \
  --build-arg GO_VERSION=1.25.5 \
  --build-arg GOPROXY=https://goproxy.cn,direct \
  -f SaFE/job-manager/installer/Dockerfile -t "$IMAGE" .

docker image inspect "$IMAGE" --format '{{.Id}} {{.Os}}/{{.Architecture}}'
docker run --rm --entrypoint /bin/sh "$IMAGE" -ec 'test -x /opt/primus-safe/job-manager/job_manager; test -s /opt/primus-safe/job-manager/run.sh'
```

看到 `COPY ./SaFE` 找不到文件时，先看当前目录。Go 依赖下载失败就把 `GOPROXY` 换成构建机能访问的代理。部署时使用 `JOB_MANAGER_IMAGE`，或在已有 Helm release 的 values 里更新 `job_manager.image`。镜像分发见[总入口](README.md#把镜像交给安装节点)。
