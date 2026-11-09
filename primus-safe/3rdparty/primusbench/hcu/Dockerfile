# syntax=docker/dockerfile:1.7

# Build with a reviewed, digest-pinned HCU/ROCm/PyTorch base and the remote
# Megatron-LM-das and train-cookbook-das as independent BuildKit contexts:
#   docker buildx build "$PRIMUSBENCH_SRC" -f "$PRIMUSBENCH_SRC/hcu/Dockerfile" \
#     --build-context megatron="$MEGATRON_SRC" \
#     --build-context cookbook="$COOKBOOK_SRC" \
#     --build-arg BASE_IMAGE=registry/image@sha256:... \
#     --build-arg GPU_PRODUCT=BW1000 --build-arg GPU_ARCH=<arch> \
#     --build-arg ROCM_VERSION=<version>
ARG BASE_IMAGE
FROM ${BASE_IMAGE}

ARG GPU_PRODUCT
ARG GPU_ARCH
ARG ROCM_VERSION

LABEL org.opencontainers.image.title="PrimusBench guided HCU runner" \
      com.amd.primusbench.protocol="primusbench.result" \
      com.amd.primusbench.launcher="fixed-mpirun-ssh" \
      com.amd.primusbench.rdma="shca"

USER root
COPY --from=megatron / /opt/Megatron-LM-das
COPY --from=cookbook / /opt/train-cookbook-das
COPY . /opt/primusbench-source
COPY hcu /opt/primusbench/hcu
COPY generated/model_cases.json /opt/primusbench/hcu/model_cases.json
COPY generated/threshold_sources.json /opt/primusbench/hcu/threshold_sources.json

# The SHCA base image owns its RDMA userspace stack. Installing Ubuntu's
# rdma-core would overwrite shca-tools files and can silently mix ABIs.
RUN set -eux; \
    export LD_LIBRARY_PATH="/opt/dtk/.hyhal/rocm_smi/lib:/opt/dtk/.hyhal/lib:${LD_LIBRARY_PATH:-}"; \
    export DEBIAN_FRONTEND=noninteractive; \
    sed -i -e '/^deb-src /d' -e '/jammy-proposed/d' /etc/apt/sources.list; \
    apt-get update; \
    apt-get install -y --no-install-recommends iproute2; \
    rm -rf /var/lib/apt/lists/*; \
    if ! command -v hy-smi >/dev/null && test -x /opt/dtk/.hyhal/bin/hy-smi; then ln -s /opt/dtk/.hyhal/bin/hy-smi /usr/local/bin/hy-smi; fi; \
    install -m 0755 /opt/Megatron-LM-das/requirements/tools/all_reduce_perf /usr/local/bin/all_reduce_perf; \
    test -n "${GPU_PRODUCT}"; \
    test -n "${GPU_ARCH}"; \
    test -n "${ROCM_VERSION}"; \
    scripts="$(find /opt/primusbench-source/examples -type f -name 'train_*.sh' | wc -l)"; test "$scripts" -gt 0; \
    test "$(grep -rl 'PRIMUSBENCH_FIXED_TORCHRUN_V1' /opt/primusbench-source/examples --include='train_*.sh' | wc -l)" = "$scripts"; \
    ! grep -R --include='train_*.sh' -- '--nnodes=1:' /opt/primusbench-source/examples; \
    test -r /opt/Megatron-LM-das/requirements/topo-508-shca.xml; \
    command -v python3; \
    command -v torchrun; \
    command -v rocminfo; \
    command -v ibv_devinfo; \
    command -v all_reduce_perf; \
    ! ldd /usr/local/bin/all_reduce_perf | grep -q 'not found'; \
    python3 -c 'import torch; assert torch.version.hip; print(torch.__version__, torch.version.hip)'; \
    python3 -m pip install --no-cache-dir -r /opt/Megatron-LM-das/requirements/requirements.txt

RUN set -eux; \
    export LD_LIBRARY_PATH="/opt/dtk/.hyhal/rocm_smi/lib:/opt/dtk/.hyhal/lib:${LD_LIBRARY_PATH:-}"; \
    torch_version="$(python3 -c 'import torch; print(torch.__version__)')"; \
    revision="$(python3 -c 'import json; print(json.load(open("/opt/primusbench/hcu/model_cases.json"))["sourceRevision"])')"; \
    python3 /opt/primusbench/hcu/tools/finalize_thresholds.py \
      /opt/primusbench/hcu/threshold_sources.json \
      /opt/primusbench/hcu/thresholds.json \
      --gpu-product "${GPU_PRODUCT}" \
      --gpu-arch "${GPU_ARCH}" \
      --rocm-version "${ROCM_VERSION}" \
      --torch-version "${torch_version}" \
      --megatron-revision "${revision}"; \
    if ! getent group 10001 >/dev/null; then groupadd --gid 10001 primusbench; fi; \
    if ! getent passwd 10001 >/dev/null; then useradd --uid 10001 --gid 10001 --no-create-home --shell /usr/sbin/nologin primusbench; fi; \
    install -d -m 0755 -o 10001 -g 10001 /tmp/primusbench-home; \
    chown -R 10001:10001 /opt/primusbench /opt/primusbench-source /opt/Megatron-LM-das /opt/train-cookbook-das; \
    find /opt/primusbench/hcu -type d -exec chmod 0755 {} +; \
    find /opt/primusbench/hcu -type f -exec chmod 0644 {} +; \
    chmod 0755 /opt/primusbench/hcu/run.sh /opt/primusbench/hcu/entrypoint.py /opt/primusbench/hcu/network_worker.py /opt/primusbench/hcu/stress_worker.py; \
    find /opt/primusbench-source/examples -type f -name 'train_*.sh' -exec chmod 0755 {} +

ENV MEGATRON_PATH=/opt/Megatron-LM-das \
    COOKBOOK_SRC=/opt/train-cookbook-das \
    PRIMUSBENCH_SRC=/opt/primusbench-source \
    PRIMUSBENCH_MODEL_ROOT=/opt/primusbench-source/examples \
    PRIMUSBENCH_MODEL_CATALOG=/opt/primusbench/hcu/model_cases.json \
    PRIMUSBENCH_MODEL_THRESHOLDS=/opt/primusbench/hcu/thresholds.json \
    GPU_PRODUCT=${GPU_PRODUCT} \
    GPU_ARCH=${GPU_ARCH} \
    ROCM_VERSION=${ROCM_VERSION} \
    NCCL_NET_PLUGIN=shca \
    NCCL_PLUGIN_P2P=ib \
    LD_LIBRARY_PATH=/opt/dtk/.hyhal/rocm_smi/lib:/opt/dtk/.hyhal/lib:${LD_LIBRARY_PATH} \
    PYTHONDONTWRITEBYTECODE=1 \
    PYTHONUNBUFFERED=1 \
    HOME=/tmp/primusbench-home

USER 10001:10001
ENTRYPOINT ["/opt/primusbench/hcu/run.sh"]
