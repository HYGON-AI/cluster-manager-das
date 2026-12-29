#!/bin/sh
set -eu
SCRIPT_DIR=$(cd -- "$(dirname -- "$0")" && pwd)
exec python3 -B "$SCRIPT_DIR/entrypoint.py" "$@"
