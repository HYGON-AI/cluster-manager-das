# KubeRay Operator

SaFE 的 RayJob head 丢失恢复依赖本仓库的 KubeRay 补丁。上游固定到 v1.4.2 对应的提交 `34ea80e0f51f80fb092cdc17ca75d4139449edef`。构建机要能访问 GitHub、Go 代理、Docker Hub 和 Quay，或使用提供这些内容的内网镜像源。

从 `primus-safe/` 根目录执行。命令在临时目录克隆上游源码，构建结束后清理临时文件。

```bash
(
  set -euo pipefail
  PATCH="$PWD/SaFE/charts/kuberay-operator-patches/v1.4.2/head-loss-native-recovery.patch"
  BUILD=$(mktemp -d)
  trap 'rm -rf -- "$BUILD"' EXIT

  git clone --branch v1.4.2 --depth 1 https://github.com/ray-project/kuberay.git "$BUILD/src"
  test "$(git -C "$BUILD/src" rev-parse HEAD)" = 34ea80e0f51f80fb092cdc17ca75d4139449edef
  git -C "$BUILD/src" apply --check "$PATCH"
  git -C "$BUILD/src" apply "$PATCH"

  mkdir "$BUILD/image"
  docker run --rm \
    -e CGO_ENABLED=1 -e GOTOOLCHAIN=local -e GOWORK=off -e GOPROXY=https://goproxy.cn,direct \
    -v "$BUILD/src/ray-operator:/src:ro" -v "$BUILD/image:/out" -w /src \
    golang:1.25.5-bookworm sh -ec '
      go test ./controllers/ray -run "TestMissingSubmittedJob|TestUpdateRayJobStatus"
      go build -tags strictfipsruntime -o /out/manager main.go
    '

  cat > "$BUILD/image/Dockerfile" <<'EOF'
FROM quay.io/kuberay/operator:v1.4.2
COPY --chown=65532:65532 manager /manager
EOF
  IMAGE="primus-safe/kuberay-operator:v1.4.2-head-recovery-$(date +%Y%m%d-%H%M%S)"
  docker build -t "$IMAGE" "$BUILD/image"
  docker image inspect "$IMAGE" --format '{{.Id}} {{json .Config.Entrypoint}} {{.Config.User}}'
  docker run --rm --entrypoint /manager "$IMAGE" --help
  printf 'KUBERAY_IMAGE=%s\n' "$IMAGE"
)
```

用最后打印的 `KUBERAY_IMAGE` 安装。已有 KubeRay release 要保留原有参数，只在维护窗口按[安装手册](../../INSTALL_SOURCE.md)第 20 节替换镜像，并与 [job-manager](job-manager.md) 一起验收。
