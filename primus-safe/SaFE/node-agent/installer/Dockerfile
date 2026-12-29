# Modified by Hygon Information Technology Co., Ltd., 2026.

# Build context MUST be SaFE/node-agent. build-bundle.sh accepts portable image
# names, then resolves their local immutable digest or Image ID for these args.
ARG BUILDER_IMAGE
ARG RUNTIME_IMAGE

FROM ${BUILDER_IMAGE} AS builder

ARG GOPROXY=https://goproxy.cn,direct
ARG GOSUMDB=sum.golang.google.cn
ARG SOURCE_DIGEST
ARG BUILD_DIGEST
ARG VERSION

ENV CGO_ENABLED=0 \
    GO111MODULE=on \
    GOPROXY=${GOPROXY} \
    GOSUMDB=${GOSUMDB}

WORKDIR /workspace/node-agent
RUN install -d /out
COPY go.mod go.sum ./
RUN test "$(go env GOVERSION)" = "go1.25.5" && go mod download
COPY . .

RUN test -n "${SOURCE_DIGEST}" && test -n "${BUILD_DIGEST}" && test -n "${VERSION}" && \
    ! grep -R -E 'github[.]com/[^/]+/SAFE/(apis|common|utils)(/|")' --include='*.go' . && \
    ! grep -E '^replace .*=> \.\./' go.mod && \
    go test ./... && \
    GOOS=linux go build -trimpath \
      -ldflags "-s -w -X main.version=${VERSION} -X main.sourceDigest=${SOURCE_DIGEST} -X main.buildDigest=${BUILD_DIGEST}" \
      -o /out/node_agent ./cmd && \
    go version -m /out/node_agent > /out/go-buildinfo.txt

FROM ${RUNTIME_IMAGE}

ENV TZ=Asia/Shanghai

ARG APP_HOME=/opt/primus-safe/node-agent
ARG APT_MIRROR
ARG SOURCE_DIGEST
ARG BUILD_DIGEST
ARG VERSION
ARG RUNTIME_PACKAGES_LOCK_B64

LABEL org.opencontainers.image.title="Primus Node Agent" \
      org.opencontainers.image.version="${VERSION}" \
      org.opencontainers.image.revision="${SOURCE_DIGEST}" \
      io.primus-safe.node-agent.source-digest="${SOURCE_DIGEST}" \
      io.primus-safe.node-agent.build-digest="${BUILD_DIGEST}"

USER root

RUN test -n "${APT_MIRROR}" && test -n "${RUNTIME_PACKAGES_LOCK_B64}" && \
    printf '%s' "${RUNTIME_PACKAGES_LOCK_B64}" | base64 -d > /tmp/runtime-packages.lock && \
    test -s /tmp/runtime-packages.lock && \
    ! grep -Ev '^[a-z0-9][a-z0-9+.-]*=[^[:space:]]+$' /tmp/runtime-packages.lock && \
    sed -i "s|http://archive.ubuntu.com/ubuntu/|${APT_MIRROR%/}/|g; s|http://security.ubuntu.com/ubuntu/|${APT_MIRROR%/}/|g" /etc/apt/sources.list && \
    ca_version="$(sed -n 's/^ca-certificates=//p' /tmp/runtime-packages.lock)" && \
    test -n "${ca_version}" && test "$(grep -c '^ca-certificates=' /tmp/runtime-packages.lock)" = 1 && \
    apt-get -o Acquire::Check-Valid-Until=false -o Acquire::https::Verify-Peer=false update && \
    env DEBIAN_FRONTEND=noninteractive apt-get -o Acquire::https::Verify-Peer=false install -y --no-install-recommends "ca-certificates=${ca_version}" && \
    rm -rf /var/lib/apt/lists/* && \
    apt-get -o Acquire::Check-Valid-Until=false update && \
    xargs -r env DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends < /tmp/runtime-packages.lock && \
    while IFS='=' read -r package expected; do \
      actual="$(dpkg-query -W -f='${Version}' "${package}")"; \
      test "${actual}" = "${expected}" || exit 1; \
    done < /tmp/runtime-packages.lock && \
    dpkg-query -W -f='${Package}=${Version}\n' > /usr/share/primus-node-agent-packages.txt && \
    cp /tmp/runtime-packages.lock /usr/share/primus-node-agent-runtime-packages.lock && \
    apt-get clean && rm -rf /var/lib/apt/lists/* /tmp/runtime-packages.lock

COPY --from=builder /out/node_agent ${APP_HOME}/node_agent
COPY --from=builder /out/go-buildinfo.txt /usr/share/primus-node-agent-go-buildinfo.txt
COPY installer/run.sh ${APP_HOME}/run.sh
COPY pkg/monitors/nhc_result.py ${APP_HOME}/nhc_result.py
COPY pkg/monitors/scripts/ ${APP_HOME}/scripts/
COPY config/ ${APP_HOME}/default-config/

RUN install -d -m 0750 ${APP_HOME}/tmp && \
    chmod 0750 ${APP_HOME}/node_agent ${APP_HOME}/run.sh && \
    find ${APP_HOME}/scripts -type f -name '*.sh' -exec chmod 0750 {} +

WORKDIR ${APP_HOME}
EXPOSE 18080
ENTRYPOINT ["/opt/primus-safe/node-agent/run.sh"]
