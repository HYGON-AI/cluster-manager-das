#!/usr/bin/env bash
set -u -o pipefail
for tool in ibv_devices ibstat; do
  command -v "$tool" >/dev/null 2>&1 || { echo "missing required tool: $tool"; exit 1; }
done
ibv_devices
failed=0
for index in 0 1 2 3; do
  dev="shca_${index}"
  [ -d "/sys/class/infiniband/$dev" ] || { echo "missing allocated HCA $dev"; failed=1; continue; }
  state="$(cat "/sys/class/infiniband/$dev/ports/1/state" 2>/dev/null || true)"
  rate="$(cat "/sys/class/infiniband/$dev/ports/1/rate" 2>/dev/null || true)"
  gids="$(find "/sys/class/infiniband/$dev/ports/1/gids" -maxdepth 1 -type f -readable -exec cat {} \; 2>/dev/null | grep -Ev '^(::|0{4}:0{4}:0{4}:0{4}:0{4}:0{4}:0{4}:0{4})$' | head -n 2)"
  printf '%s state=%s rate=%s gids=%s\n' "$dev" "$state" "$rate" "$gids"
  printf '%s' "$state" | grep -Eq '(^|:) *4: *ACTIVE|ACTIVE' || failed=1
  [ -n "$gids" ] || failed=1
done
ibstat
exit "$failed"
