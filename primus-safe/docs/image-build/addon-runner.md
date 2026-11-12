# Addon Runner

改了页面组件安装脚本、内置 Chart 或 node-agent 部署文件，可以只重建 Runner。先按 [Hook Tools](hook-tools.md) 准备基础镜像。构建需要访问 Alpine 包源和 `get.helm.sh`，Docker 要支持下面的单阶段镜像构建。

从 `primus-safe/` 根目录执行。将 `BASE_IMAGE` 设成你刚构建或导入的 Hook Tools 完整镜像名。

```bash
(
  set -euo pipefail
  read -r -p "Hook Tools image: " BASE_IMAGE
  ARCH=$(docker image inspect "$BASE_IMAGE" --format '{{.Architecture}}')
  BUILD=$(mktemp -d)
  trap 'rm -rf -- "$BUILD"' EXIT

  mkdir -p "$BUILD/bundle/charts" "$BUILD/bundle/node-agent/pkg/monitors" \
    "$BUILD/bundle/node-agent/docs" "$BUILD/bundle/node-agent/installer"
  cp -a SaFE/node-agent/charts/node-agent "$BUILD/bundle/charts/"
  cp -a 3rdparty/training-analysis/charts/training-analysis "$BUILD/bundle/charts/"
  cp -a 3rdparty/training-notification/charts/training-notification "$BUILD/bundle/charts/"
  for dir in deploy hack config charts; do
    cp -a "SaFE/node-agent/$dir" "$BUILD/bundle/node-agent/"
  done
  cp -a SaFE/node-agent/pkg/monitors/scripts "$BUILD/bundle/node-agent/pkg/monitors/"
  cp SaFE/node-agent/docs/script-runtime-contract.json "$BUILD/bundle/node-agent/docs/"
  cp SaFE/node-agent/installer/runtime-packages.txt "$BUILD/bundle/node-agent/installer/"
  cp SaFE/addons/install-builtin.sh "$BUILD/bundle/"

  IMAGE="primus-safe/addon-runner:$(date +%Y%m%d-%H%M%S)"
  docker build --build-arg BASE_IMAGE="$BASE_IMAGE" \
    --build-arg TARGETARCH="$ARCH" \
    -f SaFE/addons/Dockerfile.runner -t "$IMAGE" "$BUILD"

  docker run --rm --entrypoint /bin/bash "$IMAGE" -ec '
    helm version --short
    kubectl version --client
    test -r /opt/primus-safe/addons/charts/training-analysis/Chart.yaml
    test -r /opt/primus-safe/addons/charts/training-notification/Chart.yaml
  '
  ID=$(docker image inspect "$IMAGE" --format '{{.Id}}')
  HASH=$(printf '%s' "$ID" | cut -d: -f2 | cut -c1-12)
  OFFLINE_IMAGE="primus-safe/addon-runner:sha256-$HASH"
  docker tag "$IMAGE" "$OFFLINE_IMAGE"
  printf 'ADDON_RUNNER_IMAGE=%s\n' "$OFFLINE_IMAGE"
)
```

用最后打印的镜像名做离线分发。首次安装设 `ADDON_RUNNER_IMAGE`，已有 release 更新 `resource_manager.addon_runner_image`。保存和加载后核对完整 Image ID。Runner 的版本变化涉及后端接口时，按 [resource-manager](resource-manager.md) 和 [apiserver](apiserver.md) 分别构建。
