#!/usr/bin/env bash
# Modified by Hygon Information Technology Co., Ltd., 2026.

set -euo pipefail

script_path="$(realpath -- "${BASH_SOURCE[0]}")"
cert_dir="$(dirname -- "$script_path")"
for name in enterprise-root-ca.crt enterprise-issuing-ca.crt; do
    if [ ! -r "$cert_dir/$name" ]; then
        printf 'Missing certificate: %s\n' "$cert_dir/$name" >&2
        exit 1
    fi
done

if [ "$(id -u)" -ne 0 ]; then
    if command -v sudo >/dev/null 2>&1; then
        exec sudo -- bash "$script_path" "$@"
    fi
    echo "Run the certificate installer as root." >&2
    exit 1
fi

# Detect the distro family and pick the matching trust-store layout. Debian and
# RHEL families use different anchor dirs, update tools, and Node CA bundles.
ID="" ID_LIKE="" PRETTY_NAME=""
if [ -r /etc/os-release ]; then
    . /etc/os-release
fi
case " ${ID_LIKE:-} ${ID:-} " in
    *rhel*|*fedora*|*centos*|*rocky*|*almalinux*)
        ANCHOR_DIR=/etc/pki/ca-trust/source/anchors
        UPDATE_CMD=(update-ca-trust extract)
        NODE_BUNDLE=/etc/pki/tls/certs/ca-bundle.crt
        ;;
    *debian*|*ubuntu*)
        ANCHOR_DIR=/usr/local/share/ca-certificates
        UPDATE_CMD=(update-ca-certificates)
        NODE_BUNDLE=/etc/ssl/certs/ca-certificates.crt
        ;;
    *)
        echo "ERROR: unsupported distro: ${PRETTY_NAME:-${ID:-unknown}}" >&2
        echo "  Supported: Debian/Ubuntu and RHEL/CentOS/Rocky/Alma/Fedora families." >&2
        exit 1
        ;;
esac

ROOT_CA="$ANCHOR_DIR/enterprise-root-ca.crt"
ISSUING_CA="$ANCHOR_DIR/enterprise-issuing-ca.crt"

echo "[1/5] Installing the bundled CA certificates..."
mkdir -p "$ANCHOR_DIR"
install -m 0644 "$cert_dir/enterprise-root-ca.crt" "$ROOT_CA"
install -m 0644 "$cert_dir/enterprise-issuing-ca.crt" "$ISSUING_CA"

echo "[2/4] Updating system trust store..."
"${UPDATE_CMD[@]}"

echo "[3/5] Appending CA certs to Python certifi bundle..."
BUNDLE=""
for py in python3 python; do
    BUNDLE=$(command -v "$py" &>/dev/null && "$py" -c "import certifi; print(certifi.where())" 2>/dev/null) && break
    BUNDLE=""
done
if [ -n "$BUNDLE" ]; then
    "$py" - "$BUNDLE" "$ROOT_CA" "$ISSUING_CA" <<'PYTHON'
from pathlib import Path
import re
import ssl
import sys

bundle = Path(sys.argv[1])
pem_pattern = rb"-----BEGIN CERTIFICATE-----.*?-----END CERTIFICATE-----"
existing = {
    ssl.PEM_cert_to_DER_cert(match.decode("ascii"))
    for match in re.findall(pem_pattern, bundle.read_bytes(), flags=re.S)
}
with bundle.open("ab") as output:
    for name in sys.argv[2:]:
        pem = re.search(pem_pattern, Path(name).read_bytes(), flags=re.S).group()
        der = ssl.PEM_cert_to_DER_cert(pem.decode("ascii"))
        if der not in existing:
            output.write(b"\n" + pem + b"\n")
            existing.add(der)
PYTHON
else
    echo "Python certifi not found."
fi

echo "[4/5] Configuring Node.js to use system CA store..."
if grep -q 'NODE_EXTRA_CA_CERTS' /etc/environment 2>/dev/null; then
    echo "  NODE_EXTRA_CA_CERTS already set in /etc/environment, skipping."
else
    echo "NODE_EXTRA_CA_CERTS=$NODE_BUNDLE" >> /etc/environment
    echo "  Added NODE_EXTRA_CA_CERTS to /etc/environment."
fi

echo "[5/5] Done!"
echo ""
echo "The system now trusts the installed enterprise certificates."
echo "  If using Cursor Remote SSH, reconnect to pick up the new environment."
