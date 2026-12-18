ARG BASE_IMAGE=alpine:latest
FROM ${BASE_IMAGE}

ARG KUBECTL_VERSION=unknown
COPY kubectl /usr/local/bin/kubectl
RUN apk add --no-cache openssh-keygen jq \
    && chmod 0755 /usr/local/bin/kubectl \
    && kubectl version --client=true \
    && jq --version \
    && ssh-keygen -q -t rsa -b 2048 -f /tmp/build-check-key -N "" \
    && rm /tmp/build-check-key /tmp/build-check-key.pub
LABEL org.opencontainers.image.title="Primus-SaFE Hook Tools" \
      org.opencontainers.image.description="kubectl, OpenSSH key generation and jq for Helm lifecycle jobs" \
      org.opencontainers.image.version="${KUBECTL_VERSION}"
# OpenSSH resolves the effective UID through /etc/passwd even for key generation.
RUN if ! id -u hook-tools >/dev/null 2>&1; then \
      addgroup -S -g 65532 hook-tools \
      && adduser -S -D -H -h /tmp -u 65532 -G hook-tools hook-tools; \
    fi
USER 65532:65532
