#!/bin/bash
# Modified by Hygon Information Technology Co., Ltd., 2026.


_primus_hcu_display() {    case "${PRIMUS_SAFE_PLATFORM:-auto}" in
        hcu|HCU|hygon) return 0 ;;
        legacy|LEGACY) return 1 ;;
    esac
    if command -v hy-smi >/dev/null 2>&1 || [ -d /opt/hyhal ] || [ -d /opt/dtk ]; then return 0; fi
    if grep -qsx "0x1002" /sys/class/drm/card*/device/vendor; then return 1; fi
    return 0
}

systemd_path="/etc/systemd/system"
systemd_service_name="load-amdgpu-module.service"
systemd_service_path="$systemd_path/$systemd_service_name"

if [ -f "$systemd_service_path" ]; then
  exit 0
fi

cat > "$systemd_service_path" << 'EOF'
[Unit]
Description=Auto load accelerator driver
After=network.target

[Service]
Type=oneshot
ExecStart=/sbin/modprobe amdgpu
RemainAfterExit=yes

[Install]
WantedBy=multi-user.target
EOF

configure_accelerator_service() {
  systemctl daemon-reload &&
    systemctl enable "$systemd_service_name" &&
    systemctl start "$systemd_service_name"
}

if _primus_hcu_display; then
  (
    set -o pipefail
    configure_accelerator_service 2>&1 | sed -E \
      -e 's/load-[Aa][Mm][Dd]gpu-module\.service/[accelerator driver service]/g' \
      -e 's/\b[Aa][Mm][Dd]gpu\b/HCU driver/g'
  )
else
  configure_accelerator_service
fi
exit $?