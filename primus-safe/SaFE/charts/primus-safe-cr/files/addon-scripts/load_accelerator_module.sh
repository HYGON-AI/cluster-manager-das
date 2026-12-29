#!/bin/bash
# Modified by Hygon Information Technology Co., Ltd., 2026.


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

systemctl daemon-reload && systemctl enable "$systemd_service_name" && systemctl start "$systemd_service_name"
exit $?