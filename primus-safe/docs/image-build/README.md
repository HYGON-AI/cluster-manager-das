# Primus-SaFE 镜像构建手册

在 Linux 构建机打开 `cluster-manager-das/primus-safe/`，选要改的组件执行对应手册。先用 `docker version` 确认能访问 Docker 服务，确认构建机和部署节点的架构一致。需要 BuildKit 或 Buildx 的组件会在各自手册里说明。全新构建通常还要访问基础镜像、Go 或 npm 依赖、系统软件包源。只有离线包的现场可先在联网构建机产出镜像，再把 tar 带进去。

## 平台服务

- [apiserver](apiserver.md)
- [resource-manager](resource-manager.md)
- [job-manager](job-manager.md)
- [webhooks](webhooks.md)
- [Web 控制台](web.md)
- [Hook Tools](hook-tools.md)
- [kube-scheduler](kube-scheduler.md)

## 页面组件和训练控制器

- [Addon Runner](addon-runner.md)
- [node-agent](node-agent.md)
- [training-analysis](training-analysis.md)
- [training-notification](training-notification.md)
- [PrimusBench](primusbench.md)
- [KubeRay Operator](kuberay-operator.md)
- [Kubeflow Training Operator v1](training-operator.md)

## 按需构建的工具

- [Preprocess](preprocess.md)
- [Monarch](monarch.md)
- [A2A Gateway](a2a-gateway.md)
- [S3 Downloader](s3-downloader.md)
- [Model Downloader](model-downloader.md)
- [EvalScope](evalscope.md)
- [CI/CD Runner Proxy](cicd-runner-proxy.md)
- [CI/CD Unified Job Proxy](cicd-unified-job-proxy.md)
- [Bench 旧版命令行镜像](bench-legacy.md)

## 只准备镜像或 Chart

- [Primus Robust](robust.md)
- [HCU 设备组件](hcu-device-components.md)
- [其他外部镜像](external-images.md)

## 把镜像交给安装节点

每份构建命令都会给出镜像名。下面以一个镜像为例，在构建机把实际的完整镜像名输进去。

```bash
read -r -p "Built image reference: " IMAGE
docker image inspect "$IMAGE" --format '{{.Id}} {{.Os}}/{{.Architecture}}'
OUT_DIR="$PWD/image-output"
mkdir -p "$OUT_DIR"
ARCHIVE="$OUT_DIR/$(printf '%s' "$IMAGE" | tr '/:' '__').tar"
docker save -o "$ARCHIVE" "$IMAGE"
(cd "$OUT_DIR" && sha256sum "$(basename "$ARCHIVE")" > "$(basename "$ARCHIVE").sha256")
```

把 tar 和对应的 `.sha256` 一起发到安装侧。在它们所在的目录检查并导入。

```bash
read -r -p "Archive filename: " ARCHIVE
sha256sum -c "$ARCHIVE.sha256" && docker load -i "$ARCHIVE"
read -r -p "Built image reference: " IMAGE
docker image inspect "$IMAGE" --format '{{.Id}} {{.Os}}/{{.Architecture}}'
```

用容器运行时的镜像查询命令，核对所有可能调度该组件的节点都能找到同一个镜像引用和 Image ID。用安装器批量导入时，把归档放进配置的 `IMAGE_ARCHIVE_DIR`。能用镜像仓库的环境，也可给镜像打上仓库地址和独立标签后推送，安装时填写该完整引用。

首次安装和已有 release 升级按 [INSTALL_SOURCE.md](../../INSTALL_SOURCE.md) 执行。升级前先确认 Helm values 或页面模板用的是刚交付的镜像，再检查对应 Pod 的 `imageID` 和就绪状态。
