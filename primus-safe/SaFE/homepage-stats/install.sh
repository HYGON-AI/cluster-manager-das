#!/bin/sh
# Copyright (C) 2026 Hygon Information Technology Co., Ltd.
# SPDX-License-Identifier: Apache-2.0
set -eu
component_dir=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
python3 "$component_dir/provision.py"
kubectl apply -f "$component_dir/deployment.yaml"
kubectl -n primus-safe rollout status deployment/homepage-stats --timeout=180s
printf '%s\n' 'homepage-stats is ready. Ensure the Web image contains the exact statistics route documented in README.txt.'
