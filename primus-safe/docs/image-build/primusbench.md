# PrimusBench

这里构建的是 SaFE 页面 Bench 使用的 HCU 镜像，源码在 `3rdparty/primusbench/`。基础镜像要跟现场 DTK、HCU 型号和网络栈匹配，并包含 HCU 版 PyTorch、SHCA 用户态组件以及 `rocminfo`、`ibv_devinfo`、`all_reduce_perf`。从镜像供应方拿已验过的基础镜像，安装现场也需要准备模型源码、手册和数据目录。

## 构建完整运行镜像

从 `primus-safe/` 根目录执行。基础镜像填可拉取的完整引用，最好带 `@sha256:…`。后三项按基础镜像发布说明填写。

```bash
read -r -p "HCU base image: " BASE_IMAGE
read -r -p "HCU product: " GPU_PRODUCT
read -r -p "GPU architecture: " GPU_ARCH
read -r -p "ROCm/DTK runtime version: " ROCM_VERSION
IMAGE="primus-safe-primusbench-runtime:v1.0.0"
CONTEXT=3rdparty/primusbench

DOCKER_BUILDKIT=1 docker build \
  --build-arg BASE_IMAGE="$BASE_IMAGE" \
  --build-arg GPU_PRODUCT="$GPU_PRODUCT" \
  --build-arg GPU_ARCH="$GPU_ARCH" \
  --build-arg ROCM_VERSION="$ROCM_VERSION" \
  -f "$CONTEXT/hcu/Dockerfile" -t "$IMAGE" "$CONTEXT"

docker run --rm --entrypoint /bin/sh "$IMAGE" -ec '
  test -x /opt/primusbench/hcu/run.sh
  python3 -c "import torch; assert torch.version.hip; print(torch.__version__, torch.version.hip)"
  command -v all_reduce_perf
'
```

## 只更新 runner.py 和 entrypoint.py

已有现场验过的 PrimusBench 镜像时，可以在它上面换这两个文件。其他改动走完整构建。

```bash
BASE_IMAGE=primus-safe-primusbench-runtime:v1.0.0
docker image inspect "$BASE_IMAGE" --format '{{.Id}}'
: "${IMAGE_TAG:?Set a new release tag for the overlay}"
IMAGE="primus-safe-primusbench-runtime:$IMAGE_TAG"
DOCKER_BUILDKIT=0 docker build --pull=false \
  --build-arg BASE_IMAGE="$BASE_IMAGE" \
  -f 3rdparty/primusbench/hcu/Dockerfile.nhc-overlay \
  -t "$IMAGE" 3rdparty/primusbench
docker run --rm --entrypoint /bin/sh "$IMAGE" -ec 'test -x /opt/primusbench/hcu/run.sh'
```

使用 `PRIMUSBENCH_IMAGE` 或 Helm 的 `primusbench.image`，再到空闲 HCU 节点跑现场验收。模型目录和挂载见 [PrimusBench 目录配置](../../3rdparty/primusbench/PATHS.md)。
