# CI/CD Runner Proxy

从 `primus-safe/` 根目录执行。构建需要 Ubuntu 22.04 基础镜像和软件包源。

```bash
IMAGE="primus-safe/cicd-runner-proxy:$(date +%Y%m%d-%H%M%S)"
docker build \
  -f SaFE/docker/cicd/runner-proxy/Dockerfile -t "$IMAGE" .
docker run --rm --entrypoint /bin/sh "$IMAGE" -ec 'test -x /cicd/runner-proxy/run.sh; python3 --version'
docker image inspect "$IMAGE" --format '{{.Id}} {{.Architecture}}'
```

使用 `cicd.runner` 指定新镜像。镜像分发见[总入口](README.md#把镜像交给安装节点)。
