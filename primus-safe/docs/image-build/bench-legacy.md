# Bench 旧版命令行镜像

`Bench/` 的镜像用于旧版 SSH/Ansible 基准测试。SaFE 网页里的 Bench 使用[独立的 PrimusBench 运行镜像](primusbench.md)。

从 `primus-safe/` 根目录执行。下面是仓库中 ROCm 6.4.3、gfx942 的一套构建参数。需要同版本的 `primussafe/pytorch:rocm6.4.3_gfx942_ubuntu22.04_py3.10` 和可访问的软件包源。用其他平台时，从 `Bench/build_rocm*.sh` 选择匹配的参数和基础镜像。

```bash
IMAGE="primussafe/primusbench:rocm6.4.3_gfx942_ubuntu22.04_$(date +%Y%m%d-%H%M%S)"
docker build --build-arg ROCM_VERSION=6.4.3 --build-arg GPU_ARCHS=gfx942 \
  --build-arg OS_VERSION=22.04 --build-arg OS_NAME=ubuntu --build-arg PY_VERSION=3.10 \
  -f Bench/Dockerfile -t "$IMAGE" Bench
docker run --rm --entrypoint /bin/sh "$IMAGE" -ec 'test -x /opt/primusbench/run.sh'
```

如果基础镜像也需要重建，先查看 `Bench/pytorch/` 中同一平台的构建脚本。基准测试本身需要对应硬件和空闲测试节点。
