# A2A Gateway

从 `primus-safe/` 根目录执行。需要 Go 1.25.5 和 Alpine 基础镜像。

```bash
IMAGE="primus-safe/a2a-gateway:$(date +%Y%m%d-%H%M%S)"
docker build --build-arg GO_VERSION=1.25.5 --build-arg GOPROXY=https://goproxy.cn,direct \
  -f SaFE/a2a-gateway/Dockerfile -t "$IMAGE" .
docker run --rm --entrypoint /bin/sh "$IMAGE" -ec 'test -x /usr/local/bin/a2a-gateway'
docker image inspect "$IMAGE" --format '{{.Id}} {{.Architecture}}'
```

使用 `a2a_gateway.image` 指定新镜像。镜像分发见[总入口](README.md#把镜像交给安装节点)。
