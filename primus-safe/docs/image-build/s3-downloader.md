# S3 Downloader

从 `primus-safe/` 根目录执行。构建依赖 Go 1.25.5、Alpine 和 Go 模块代理。

```bash
IMAGE="primus-safe/s3-downloader:$(date +%Y%m%d-%H%M%S)"
docker build \
  -f SaFE/common/pkg/s3/cmd/s3-downloader/Dockerfile -t "$IMAGE" .
docker run --rm --entrypoint /bin/sh "$IMAGE" -ec 'test -x /app/s3-downloader'
docker image inspect "$IMAGE" --format '{{.Id}} {{.Architecture}}'
```

使用 `ops_job.download_image` 指定新镜像。镜像分发见[总入口](README.md#把镜像交给安装节点)。
