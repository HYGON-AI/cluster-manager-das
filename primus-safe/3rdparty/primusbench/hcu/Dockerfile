# syntax=docker/dockerfile:1.7

# Use a reviewed HCU/ROCm/PyTorch base with SHCA userspace and
# all_reduce_perf on PATH. The model training environment comes from
# the submitted image.
ARG BASE_IMAGE
FROM ${BASE_IMAGE}

ARG GPU_PRODUCT
ARG GPU_ARCH
ARG ROCM_VERSION

LABEL org.opencontainers.image.title="PrimusBench guided HCU runner" \
      io.primusbench.protocol="primusbench.result" \
      io.primusbench.launcher="fixed-mpirun-ssh" \
      io.primusbench.rdma="shca"

USER root
COPY . /opt/primusbench-source
COPY hcu /opt/primusbench/hcu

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
    test -n "${GPU_PRODUCT}"; \
    test -n "${GPU_ARCH}"; \
    test -n "${ROCM_VERSION}"; \
    command -v python3; \
    command -v rocminfo; \
    command -v ibv_devinfo; \
    command -v all_reduce_perf; \
    ! ldd "$(command -v all_reduce_perf)" | grep -q 'not found'; \
    python3 -c 'import torch; assert torch.version.hip; print(torch.__version__, torch.version.hip)'

RUN set -eux; \
    export LD_LIBRARY_PATH="/opt/dtk/.hyhal/rocm_smi/lib:/opt/dtk/.hyhal/lib:${LD_LIBRARY_PATH:-}"; \
    if ! getent group 10001 >/dev/null; then groupadd --gid 10001 primusbench; fi; \
    if ! getent passwd 10001 >/dev/null; then useradd --uid 10001 --gid 10001 --no-create-home --shell /usr/sbin/nologin primusbench; fi; \
    install -d -m 0755 -o 10001 -g 10001 /tmp/primusbench-home; \
    chown -R 10001:10001 /opt/primusbench /opt/primusbench-source; \
    find /opt/primusbench/hcu -type d -exec chmod 0755 {} +; \
    find /opt/primusbench/hcu -type f -exec chmod 0644 {} +; \
    chmod 0755 /opt/primusbench/hcu/run.sh /opt/primusbench/hcu/entrypoint.py /opt/primusbench/hcu/network_worker.py /opt/primusbench/hcu/stress_worker.py

ENV PRIMUSBENCH_SRC=/opt/primusbench-source \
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
