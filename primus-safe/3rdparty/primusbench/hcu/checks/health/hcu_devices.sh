#!/usr/bin/env bash
set -u -o pipefail
for tool in hy-smi rocminfo; do
  command -v "$tool" >/dev/null 2>&1 || { echo "missing required tool: $tool"; exit 1; }
done
test -r /dev/kfd || { echo "/dev/kfd is not readable"; exit 1; }
hy-smi -L 2>&1 || hy-smi --showproductname 2>&1 || { echo "hy-smi inventory failed"; exit 1; }
rocminfo 2>&1 | sed -n '1,160p'
exit ${PIPESTATUS[0]}
