# Monarch

从 `primus-safe/` 根目录执行。构建需要 Docker Buildx、`tasimage/primus:pr-563` 基础镜像的访问权限，以及跟现场训练栈配套的 `ainic`、`torchtitan`、`torchft` 源码目录。目录用绝对路径，HCU 架构从实际基础镜像和节点规格确认。

```bash
read -r -p "ainic source directory: " AINIC_SRC
read -r -p "torchtitan source directory: " TORCHTITAN_SRC
read -r -p "torchft source directory: " TORCHFT_SRC
read -r -p "GPU architecture: " GPU_ARCH
IMAGE="primus-safe/monarch:$(date +%Y%m%d-%H%M%S)"
docker buildx build --load \
  --build-arg GPU_ARCH="$GPU_ARCH" \
  --build-context ainic="$AINIC_SRC" \
  --build-context torchtitan="$TORCHTITAN_SRC" \
  --build-context torchft="$TORCHFT_SRC" \
  -f SaFE/docker/monarch/Dockerfile -t "$IMAGE" SaFE/docker/monarch
docker run --rm --entrypoint /bin/bash "$IMAGE" -ec '
  test -s /workspace/monarch/client.py
  test -s /workspace/monarch/start_mesh.sh
  python3 -c "import torch; print(torch.__version__)"
'
```

Helm 对应 `monarch.image`。连节点跑 mesh 的检查留到准备好的测试集群，先确认 HCU 资源可用。
