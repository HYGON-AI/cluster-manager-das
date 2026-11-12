# Kubeflow Training Operator v1

要重编管理 PyTorchJob 的控制器时，从 `primus-safe/` 根目录执行。这里使用仓库自带的 v1 Dockerfile，构建机需要能访问 Go 依赖、Docker Hub 和 Google Distroless 仓库。

```bash
TAG="$(date +%Y%m%d-%H%M%S)"
IMAGE="primus-safe/training-operator:v1-$TAG"
CONTEXT=3rdparty/training-operator
docker build -f "$CONTEXT/build/images/training-operator/Dockerfile" \
  -t "$IMAGE" "$CONTEXT"
docker image inspect "$IMAGE" --format '{{.Id}} {{json .Config.Entrypoint}}'
docker run --rm "$IMAGE" --help
```

安装时使用 `TRAINING_OPERATOR_IMAGE`，并沿用仓库中的 v1 CRD 和部署清单。已有集群按[安装手册](../../INSTALL_SOURCE.md)第 6.1 节先确认控制器和 CRD 的版本，再走现场的升级流程。训练任务使用的 PyTorch 镜像单独准备。
