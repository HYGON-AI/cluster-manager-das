# 安装依赖的外部镜像

PostgreSQL、OpenSearch、Grafana、日志采集组件、设备插件和调度器配套 controller 等，按现场安装清单取镜像。本仓库的 Helm Chart 和 YAML 提供部署配置，相关程序源码由各组件上游或供应方维护。

先看根目录 `IMAGES.txt`，再跟 [安装手册的镜像准备步骤](../../INSTALL_SOURCE.md) 和现场 values 对照。`IMAGES.txt` 是参考清单，实际引用以当前安装配置为准。尤其留意镜像仓库、完整标签和节点架构。

在能访问镜像仓库的机器上执行。私有仓库先按现场方式登录。

```bash
read -r -p "Full image reference: " IMAGE
docker pull "$IMAGE"
docker image inspect "$IMAGE" --format '{{.Id}} {{.Os}}/{{.Architecture}}'
ARCHIVE="$(mktemp -d)/image.tar"
docker save -o "$ARCHIVE" "$IMAGE"
sha256sum "$ARCHIVE"
```

已经拿到离线包时，直接用 `docker load -i /实际路径/镜像.tar`，再用 `docker image inspect` 核对完整镜像引用和 ID。带给集群的 tar 要保留安装配置里使用的标签。
