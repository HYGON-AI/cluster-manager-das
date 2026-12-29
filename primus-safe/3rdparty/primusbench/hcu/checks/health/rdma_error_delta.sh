#!/usr/bin/env bash
set -u -o pipefail
tmp="${TMPDIR:-/tmp}/primusbench-rdma-counters.$$"
trap 'rm -f "$tmp"' EXIT
sample() {
  for index in 0 1 2 3; do
    base="/sys/class/infiniband/shca_${index}/ports/1/counters"
    [ -d "$base" ] || continue
    for name in symbol_error port_rcv_errors port_xmit_discards link_error_recovery link_downed; do
      [ -r "$base/$name" ] && printf '%s %s %s\n' "$index" "$name" "$(cat "$base/$name")"
    done
  done
}
before="$(sample)"
[ -n "$before" ] || { echo "no readable SHCA error counters"; exit 2; }
printf '%s\n' "$before" > "$tmp"
sleep 2
after="$(sample)"
failed=0
while read -r index name value; do
  previous="$(awk -v i="$index" -v n="$name" '$1==i && $2==n {print $3}' "$tmp")"
  printf 'shca_%s %s before=%s after=%s\n' "$index" "$name" "$previous" "$value"
  case "$previous:$value" in
    *[!0-9:]*|'':*) exit 2 ;;
  esac
  [ "$value" -lt "$previous" ] && exit 2
  [ "$value" -gt "$previous" ] && failed=1
done <<EOF
$after
EOF
exit "$failed"
