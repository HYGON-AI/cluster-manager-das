#!/bin/sh
# SPDX-License-Identifier: Apache-2.0

# Copyright (C) 2026 Hygon Information Technology Co., Ltd.

set -eu

RESOLVER_IP="$(awk '/^nameserver/{print $2; exit}' /etc/resolv.conf)"
if [ -z "${RESOLVER_IP}" ]; then
    RESOLVER_IP="10.96.0.10"
fi

: "${SAFE_API_UPSTREAM:=http://127.0.0.1:18088}"
: "${SAFE_GRAFANA_UPSTREAM:=http://127.0.0.1:13000}"

export RESOLVER_IP SAFE_API_UPSTREAM SAFE_GRAFANA_UPSTREAM
envsubst '${RESOLVER_IP} ${SAFE_API_UPSTREAM} ${SAFE_GRAFANA_UPSTREAM}' \
    < /etc/nginx/templates/safe.conf.template \
    > /etc/nginx/conf.d/default.conf

exec nginx -g 'daemon off;'
