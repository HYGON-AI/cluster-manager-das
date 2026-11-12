# training-notification

从 `primus-safe/` 根目录开始。 构建上下文用本仓库 `3rdparty` 里的组件目录。

```bash
TAG="$(date +%Y%m%d-%H%M%S)"
IMAGE="primus-safe/training-notification:$TAG"
CONTEXT="3rdparty/training-notification"
docker build \
  -f "$CONTEXT/Dockerfile" -t "$IMAGE" "$CONTEXT"

docker image inspect "$IMAGE" --format '{{.Id}} {{.Architecture}}'
docker run --rm "$IMAGE" -h
```

Dockerfile 使用 Go 1.25.5、Alpine 3.20 和 `https://goproxy.cn,direct`。如果构建机访问不了该代理，先按现场网络修改 Dockerfile 中的 `GOPROXY`。首次安装使用 `NOTIFICATION_IMAGE`，已有组件更新 `3rdparty/training-notification/charts/training-notification` 的 `image.repository` 和 `image.tag`。 镜像分发见[总入口](README.md#把镜像交给安装节点)。
