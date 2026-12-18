#!/usr/bin/env bash
set -u -o pipefail
command -v hy-smi >/dev/null 2>&1 || { echo "missing required tool: hy-smi"; exit 1; }
output="$(hy-smi --healthcheck 2>&1)"; rc=$?
printf '%s\n' "$output"
if [ "$rc" -ne 0 ]; then
  printf '%s' "$output" | grep -Eqi 'unknown option|unrecognized|not supported' && exit 2
  exit 1
fi
printf '%s' "$output" | grep -Eqi 'fail|critical|unhealthy|error[^:]*:[[:space:]]*[1-9]' && exit 1
exit 0
