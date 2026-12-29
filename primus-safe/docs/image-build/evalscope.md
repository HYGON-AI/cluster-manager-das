# EvalScope

从 `primus-safe/` 根目录执行。构建需要能访问 Python 基础镜像、Debian 软件包和 PyPI。

```bash
IMAGE="primus-safe/evalscope:$(date +%Y%m%d-%H%M%S)"
docker build \
  -f SaFE/docker/evalscope/Dockerfile -t "$IMAGE" SaFE/docker/evalscope
docker run --rm --entrypoint /bin/sh "$IMAGE" -ec 'evalscope --help'
docker image inspect "$IMAGE" --format '{{.Id}} {{.Architecture}}'
```

使用 `ops_job.evalscope_image` 指定新镜像。镜像分发见[总入口](README.md#把镜像交给安装节点)。
