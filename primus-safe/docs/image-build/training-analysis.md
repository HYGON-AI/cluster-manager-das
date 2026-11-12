# training-analysis

从 `primus-safe/` 根目录开始。 构建上下文用本仓库 `3rdparty` 里的组件目录。

```bash
TAG="$(date +%Y%m%d-%H%M%S)"
IMAGE="training-analysis:$TAG"
CONTEXT="3rdparty/training-analysis"
docker build \
  --build-arg GOPROXY=https://goproxy.cn,direct \
  -f "$CONTEXT/Dockerfile" -t "$IMAGE" "$CONTEXT"

docker image inspect "$IMAGE" --format '{{.Id}} {{.Architecture}}'
docker run --rm "$IMAGE" -h
docker run --rm --entrypoint python3 "$IMAGE" -c 'from pathlib import Path; assert Path("/app/parser/worker.py").is_file()'
```

Dockerfile 会先执行 `go test ./...`，再把 Go 程序和 Python 解析器打进同一个镜像。首次安装使用 `ANALYSIS_IMAGE`，已有组件更新 `3rdparty/training-analysis/charts/training-analysis` 的 `image.repository` 和 `image.tag`。 镜像分发见[总入口](README.md#把镜像交给安装节点)。
