# Hook Tools

SaFE 的 Helm 安装任务用这个镜像运行 `kubectl`、`ssh-keygen` 和 `jq`。构建脚本会从构建机取一个 Linux 版 `kubectl`，请选跟集群兼容、与镜像架构一致的版本。脚本构建后会启动临时容器检查工具。

从 `primus-safe/` 根目录执行。

```bash
KUBECTL_BIN="$(command -v kubectl)"
"$KUBECTL_BIN" version --client
IMAGE="primus-safe/hook-tools:$(date +%Y%m%d-%H%M%S)"
KUBECTL_BIN="$KUBECTL_BIN" IMAGE="$IMAGE" bash SaFE/docker/hook-tools/build.sh
docker image inspect "$IMAGE" --format '{{.Id}} {{.Architecture}}'
```

构建需要 Alpine 基础镜像和 APK 仓库。Helm values 对应 `hooks.tools_image`，Addon Runner 也可以用这次构建的镜像作为基础镜像。
