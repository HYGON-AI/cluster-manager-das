#!/usr/bin/env bash
set -u -o pipefail
command -v lspci >/dev/null 2>&1 || { echo "missing required tool: lspci"; exit 1; }
lspci -Dnn | grep -Ei 'display|vga|3d|infiniband|network|processing accelerators' || { echo "no HCU/RDMA PCIe devices visible"; exit 1; }

# Restrict link validation to the devices that PrimusBench actually exercises.
# Scanning every PCI function incorrectly reports normal low-speed devices (for
# example BMC graphics and chipset endpoints) as HCU/RDMA failures.
declare -A targets=()
for link in /sys/class/drm/card[0-9]*/device; do
  [ -e "$link" ] || continue
  [ "$(cat "$link/vendor" 2>/dev/null || true)" = "0x1d94" ] || continue
  bdf="$(basename "$(readlink -f "$link")")"
  targets["$bdf"]="HCU"
done
for link in /sys/class/infiniband/shca_*/device; do
  [ -e "$link" ] || continue
  bdf="$(basename "$(readlink -f "$link")")"
  targets["$bdf"]="SHCA"
done

[ "${#targets[@]}" -gt 0 ] || { echo "no HCU/SHCA PCIe devices resolved from sysfs"; exit 1; }
checked=0
failed=0
for bdf in $(printf '%s\n' "${!targets[@]}" | sort); do
  dev="/sys/bus/pci/devices/$bdf"
  [ -r "$dev/current_link_speed" ] || continue
  [ -r "$dev/current_link_width" ] || continue
  checked=$((checked + 1))
  cur_speed="$(cat "$dev/current_link_speed")"
  cur_width="$(cat "$dev/current_link_width")"
  max_speed="$(cat "$dev/max_link_speed" 2>/dev/null || true)"
  max_width="$(cat "$dev/max_link_width" 2>/dev/null || true)"
  printf '%s %s current=%s x%s max=%s x%s\n' "${targets[$bdf]}" "$bdf" "$cur_speed" "$cur_width" "$max_speed" "$max_width"
  if [ "$cur_width" = "0" ] || { [[ "$cur_width" =~ ^[0-9]+$ ]] && [[ "$max_width" =~ ^[0-9]+$ ]] && [ "$cur_width" -lt "$max_width" ]; }; then
    echo "link width degraded for ${targets[$bdf]} $bdf" >&2
    failed=1
  fi
  cur_rate="${cur_speed%% *}"
  max_rate="${max_speed%% *}"
  if [[ "$cur_rate" =~ ^[0-9]+([.][0-9]+)?$ ]] && [[ "$max_rate" =~ ^[0-9]+([.][0-9]+)?$ ]] && awk -v current="$cur_rate" -v maximum="$max_rate" 'BEGIN { exit !(current < maximum) }'; then
    echo "link speed degraded for ${targets[$bdf]} $bdf" >&2
    failed=1
  fi
done
[ "$checked" -eq "${#targets[@]}" ] || { echo "PCIe link state missing: resolved=${#targets[@]} checked=$checked" >&2; exit 2; }
exit "$failed"
