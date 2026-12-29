# Preprocess 节点初始化镜像

从 `primus-safe/` 根目录执行。根目录的 `.dockerignore` 会排除 `Web/`，而这个 Dockerfile 需要 Web 里的证书安装脚本，所以先在临时目录凑齐构建上下文。用支持 BuildKit 的 Docker。

```bash
(
  set -euo pipefail
  BUILD=$(mktemp -d)
  trap 'rm -rf -- "$BUILD"' EXIT
  mkdir -p "$BUILD/SaFE/docker" "$BUILD/Web/apps/safe/public"
  cp -a SaFE/docker/preprocess "$BUILD/SaFE/docker/"
  cp -a Web/apps/safe/public/setup-certs "$BUILD/Web/apps/safe/public/"
  IMAGE="primus-safe/preprocess:$(date +%Y%m%d-%H%M%S)"
  DOCKER_BUILDKIT=1 docker build --build-arg PRIMUS_SAFE_PLATFORM=hcu \
    -f "$BUILD/SaFE/docker/preprocess/Dockerfile" -t "$IMAGE" "$BUILD"
  docker run --rm --entrypoint /bin/sh "$IMAGE" -ec '
    test -x /preprocess/launcher.sh
    test -d /preprocess/setup-certs
  '
  printf 'preprocess.image=%s\n' "$IMAGE"
)
```

现场确实要打包驱动或 RCCL、ANP 时，把批准使用的文件先放进临时上下文，再把相对于上下文的路径传给 `BNXT_DRIVER_PATH`、`AINIC_DRIVER_PATH`、`RCCL_PATH` 或 `ANP_PATH`。构建后进容器确认文件在 `/preprocess/drivers` 或 `/preprocess/apps`。使用 `preprocess.image` 部署。
