# Model Downloader

从 `primus-safe/` 根目录执行。构建需要能访问 Python 基础镜像、Debian 软件包和 PyPI。

```bash
IMAGE="primus-safe/model-downloader:$(date +%Y%m%d-%H%M%S)"
docker build \
  -f SaFE/docker/model-downloader/Dockerfile -t "$IMAGE" SaFE/docker/model-downloader
docker run --rm --entrypoint /bin/sh "$IMAGE" -ec 'huggingface-cli --help >/dev/null; aws --version'
docker image inspect "$IMAGE" --format '{{.Id}} {{.Architecture}}'
```

使用 使用模型下载任务的镜像字段 指定新镜像。镜像分发见[总入口](README.md#把镜像交给安装节点)。
