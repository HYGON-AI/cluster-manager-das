# 60 项检测脚本运行契约

本文件说明每个 HCU 检测脚本在哪个命名空间执行、关键命令从哪里取得，以及命令缺失时的结果。机器可读的唯一清单是 [`script-runtime-contract.json`](script-runtime-contract.json)，静态校验入口是：

```bash
python3 hack/validate_script_runtime_contract.py --module-root .
```

`hack/config_tool.py` 也会自动执行同一校验，因此配置打包、Chart 漂移检查和安装前校验不能绕开运行契约。

## 统一语义

- `image`：命令来自 Node Agent 镜像文件系统。即使进程进入宿主机 `net` 或 `uts` 命名空间，也不会因此看到宿主机命令。
- `host`：通用命令在宿主机 mount namespace 内解析；命令必须由宿主机提供。
- `vendor-host`：`hy-smi`、`shcacli`、`mlnx_qos` 等厂商工具在宿主机 mount namespace 内解析。
- 返回 `0`：最近一次有效检查健康，清除该 ID 的活动 Condition；standalone 同时精确移除自身 taint。
- 返回 `1`：确认检测到故障，写入 `primus-safe.<ID>=True`；仅 standalone 且策略显式 `action: taint` 时由 Node Agent 写 taint。
- 返回 `2`、超时或被信号终止：执行结果未知，只写执行异常 JSON 日志，不新增故障、不发送故障告警，也不清除已有 Condition/taint；必须等待以后明确返回 `0` 才恢复。
- 表中 `host:mount+net` 表示脚本进入 PID 1 的宿主机 mount 和 net namespace；`container` 表示不执行初始 `nsenter`。

## 远端只读基线（m09r2n10，2026-08-11）

- `shcacli` 位于 `/usr/sbin/shcacli`。
- `hy-smi` 位于 `/usr/local/hyhal/bin/hy-smi`，并可能位于版本化 `/opt/dtk-*/.hyhal/bin/hy-smi`。11 个实际使用 `hy-smi` 的 GPU 脚本必须同时发现这两类路径。
- `mlnx_qos` 和 `nvme` 不存在。因此 108 在适用 MLNX RoCE 硬件上应返回 `2`；301/302 当前也返回 `2`，不能误报节点硬故障。
- `ibstat`、`ibv_devices`、`ibv_devinfo`、`ibportstate`、`rdma`、`ethtool`、`lspci`、`ip`、`ping` 存在。
- 实际调用 `shcacli` 的 119、121、122、123、124，以及调用 `mlnx_qos` 的 108，必须进入宿主机 mount+net namespace。120 仅保留未调用的辅助函数文本，不属于 `shcacli` 调用集合。
- 109、114、120 初始只进入 net namespace。114/120 的通用命令全部由镜像提供；109 仅把真正的宿主机 `dcb` 调用再次包进 mount+net `nsenter`。

## 完整目录

| ID / 脚本 | 执行位置 | 关键命令及来源 | 缺失/不可读语义 |
|---|---|---|---|
| 001 / `gpu_hy_smi_001.sh` | `host:mount` | hy-smi [vendor-host] | `applicable-hardware-and-command-missing=>exit2` |
| 002 / `gpu_bad_pages_002.sh` | `host:mount` | hy-smi [vendor-host]; awk [host] | `applicable-hardware-and-command-missing=>exit2` |
| 003 / `gpu_version_003.sh` | `host:mount` | hy-smi [vendor-host] | `applicable-hardware-and-command-missing=>exit2` |
| 004 / `gpu_ipc_handle_004.sh` | `host:mount` | journalctl,dmesg,awk,grep [host] | `journalctl-unusable-and-dmesg-missing-or-unreliable=>exit2` |
| 005 / `gpu_topology_005.sh` | `host:mount` | hy-smi [vendor-host] | `applicable-hardware-and-command-missing=>exit2` |
| 006 / `gpu_card_count_006.sh` | `host:mount` | hy-smi [vendor-host]; grep [host] | `hy-smi-missing=>exit2;card-count-not-8=>exit1` |
| 007 / `gpu_ras_007.sh` | `host:mount` | hy-smi [vendor-host]; awk,sort,cut,sed,sleep [host] | `applicable-hardware-and-command-missing=>exit2` |
| 008 / `gpu_kfd_008.sh` | `container` | /dev/kfd [host-interface] | `no-external-command;/dev/kfd-missing-invalid-or-inaccessible=>exit1` |
| 009 / `gpu_temperature_009.sh` | `host:mount` | hy-smi [vendor-host]; awk,grep [host] | `applicable-hardware-and-command-missing=>exit2` |
| 010 / `gpu_hsl_link_010.sh` | `host:mount` | journalctl,dmesg,awk,grep [host] | `journalctl-unusable-and-dmesg-missing-or-unreliable=>exit2` |
| 011 / `gpu_healthcheck_011.sh` | `host:mount` | hy-smi [vendor-host]; grep [host] | `applicable-hardware-and-command-missing=>exit2` |
| 012 / `gpu_hsl_status_012.sh` | `host:mount` | hy-smi [vendor-host]; awk,grep,sort,sleep [host] | `applicable-hardware-and-command-missing=>exit2` |
| 013 / `gpu_pcie_replay_013.sh` | `host:mount` | hy-smi [vendor-host]; awk,sleep [host] | `applicable-hardware-and-command-missing=>exit2` |
| 014 / `gpu_firmware_consistency_014.sh` | `host:mount` | hy-smi [vendor-host]; awk [host] | `applicable-hardware-and-command-missing=>exit2` |
| 015 / `gpu_kernel_faults_015.sh` | `host:mount` | journalctl,dmesg,awk,grep [host] | `journalctl-unusable-and-dmesg-missing-or-unreliable=>exit2` |
| 101 / `net_rdma_count_101.sh` | `host:mount+net` | rdma,readlink,awk,grep [host] | `required-command-missing=>exit2` |
| 102 / `net_hca_driver_102.sh` | `host:mount+net` | readlink [host] | `required-command-missing-or-driver-path-unreadable=>exit2` |
| 103 / `net_interface_link_103.sh` | `host:mount+net` | readlink [host] | `required-command-missing-or-interface-mapping-unreadable=>exit2` |
| 104 / `net_ibv_devices_104.sh` | `host:mount+net` | ibv_devices,grep [host] | `required-command-missing=>exit2` |
| 105 / `net_roce_v2_105.sh` | `host:mount+net` | readlink [host] | `required-command-missing-or-GID-mapping-unreadable=>exit2` |
| 106 / `net_gid_106.sh` | `host:mount+net` | readlink [host] | `required-command-missing-or-GID-table-unreadable=>exit2` |
| 107 / `net_ib_status_107.sh` | `host:mount+net` | ibstat,grep,readlink [host] | `required-command-missing=>exit2` |
| 108 / `net_mlnx_qos_108.sh` | `host:mount+net` | mlnx_qos [vendor-host]; dcb,awk,nsenter [host] | `applicable-MLNX-RoCE-and-command-missing=>exit2` |
| 109 / `net_dcb_pfc_109.sh` | `host:net` | nsenter,awk [image]; dcb [host@mount+net] | `applicable-RoCE-and-host-dcb-missing=>exit2` |
| 110 / `net_ethtool_stats_110.sh` | `host:mount+net` | ethtool,awk,readlink [host] | `applicable-RoCE-and-command-missing=>exit2` |
| 111 / `net_ip_rule_111.sh` | `host:mount+net` | ip,grep [host] | `required-command-missing=>exit2` |
| 112 / `net_resolv_conf_112.sh` | `host:mount` | awk [host] | `required-command-missing-or-resolv-conf-unreadable=>exit2` |
| 113 / `net_systemd_resolved_113.sh` | `host:mount+pid+net` | systemctl,readlink [host]; resolvectl [host(optional)] | `systemctl-missing=>exit2;resolvectl-missing=>fallback-without-false-health` |
| 114 / `net_link_speed_mtu_114.sh` | `host:mount+net` | ethtool,ibv_devinfo,ibportstate,awk,readlink [host] | `protocol-applicable-host-command-missing=>exit2` |
| 115 / `net_driver_firmware_pcie_115.sh` | `host:mount+net` | lspci,readlink,awk,grep,sed [host] | `required-command-missing=>exit2` |
| 116 / `net_error_counter_delta_116.sh` | `host:mount+net` | ethtool,awk,readlink,sleep,sort [host] | `protocol-applicable-command-missing=>exit2` |
| 117 / `net_route_reachability_117.sh` | `host:mount+net` | ip,ping,awk,readlink [host] | `required-command-missing-or-route-target-undeterminable=>exit2` |
| 118 / `net_mlnx_temperature_118.sh` | `host:mount+net` | awk,readlink [host] | `MLNX-sensor-unavailable-or-unparseable=>exit2` |
| 119 / `net_shca_device_status_119.sh` | `host:mount+net` | shcacli [vendor-host]; python3,ibportstate,readlink,sed [host] | `applicable-SHCA-and-command-missing=>exit2` |
| 120 / `net_shca_pcie_120.sh` | `host:net` | lspci,readlink,awk,grep,sed [image] | `required-image-command-missing=>exit2;shcacli-helper-text-is-not-invoked` |
| 121 / `net_shca_temperature_121.sh` | `host:mount+net` | shcacli [vendor-host]; python3,awk,grep,readlink,sed [host] | `applicable-SHCA-and-command-missing=>exit2` |
| 122 / `net_shca_ber_122.sh` | `host:mount+net` | shcacli [vendor-host]; python3,awk,readlink,sed,sleep [host] | `applicable-SHCA-and-command-missing=>exit2` |
| 123 / `net_shca_performance_123.sh` | `host:mount+net` | shcacli [vendor-host]; python3,readlink,sed,sleep,sort [host] | `applicable-SHCA-and-command-missing=>exit2` |
| 124 / `net_shca_counters_124.sh` | `host:mount+net` | shcacli [vendor-host]; python3,ibstat,ibportstate,ibv_devinfo,ethtool,awk,readlink,sleep,sort,cut [host] | `applicable-SHCA-or-protocol-command-missing=>exit2` |
| 125 / `net_kernel_faults_125.sh` | `host:mount+net` | journalctl,dmesg,awk,grep,readlink [host] | `journalctl-unusable-and-dmesg-missing-or-unreliable=>exit2` |
| 201 / `sys_acs_201.sh` | `host:mount` | lspci,grep [host] | `required-command-missing=>exit2` |
| 202 / `sys_iommu_202.sh` | `host:mount` | journalctl,dmesg,grep [host] | `journalctl-unusable-and-dmesg-missing=>exit2` |
| 203 / `sys_container_runtime_203.sh` | `host:mount+pid+net` | ps,systemctl,pgrep,awk,grep [host]; crictl [host(optional)] | `required-command-missing=>exit2;crictl-missing=>socket-and-service-check-continues` |
| 204 / `sys_kernel_faults_204.sh` | `host:mount` | journalctl,dmesg,awk,grep [host] | `journalctl-unusable-and-dmesg-missing-or-unreliable=>exit2` |
| 205 / `sys_hostname_205.sh` | `host:uts` | hostname [image] | `image-hostname-command-missing=>exit2` |
| 206 / `sys_pcie_bus_error_206.sh` | `host:mount` | journalctl,dmesg,lspci,awk,grep,sed [host] | `required-command-missing-or-kernel-window-unreliable=>exit2` |
| 207 / `sys_pcie_link_207.sh` | `host:mount+net` | lspci,readlink,awk,grep,sed [host] | `required-command-missing=>exit2` |
| 208 / `sys_timezone_208.sh` | `host:mount` | date [host] | `required-command-missing=>exit2` |
| 209 / `sys_resource_pressure_209.sh` | `host:mount+pid` | awk,nproc [host] | `required-command-missing-or-proc-data-unparseable=>exit2` |
| 210 / `sys_edac_210.sh` | `host:mount` | /sys/devices/system/edac/mc [host-interface] | `EDAC-absent=>exit0-not-applicable;present-but-unreadable-or-unparseable=>exit2` |
| 211 / `sys_run_nhc_211.sh` | `host:mount+uts+ipc+net` | python3,nsenter,timeout [image]; run_nhc [vendor-host] | `execution-unavailable=>exit2;all-findings-filtered=>exit3` |
| 301 / `disk_nvme_count_301.sh` | `container` | nvme,python3 [image] | `image-nvme-or-python3-missing=>exit2` |
| 302 / `disk_nvme_health_302.sh` | `container` | nvme,python3 [image] | `image-nvme-or-python3-missing=>exit2` |
| 303 / `disk_wekafs_d_state_303.sh` | `host:mount+pid` | findmnt,ps,awk,grep,sed [host] | `required-command-missing=>exit2` |
| 304 / `disk_filesystem_usage_304.sh` | `host:mount` | df,awk [host] | `required-host-command-missing=>exit2` |
| 305 / `disk_mount_integrity_305.sh` | `host:mount` | findmnt,awk,readlink [host] | `required-command-missing-or-fstab-unparseable=>exit2` |
| 306 / `disk_inode_usage_306.sh` | `host:mount` | findmnt,df,timeout,awk [host] | `required-command-missing=>exit2` |
| 307 / `disk_remote_storage_access_307.sh` | `host:mount` | findmnt,timeout,stat,grep [host] | `required-command-missing-or-mount-discovery-unreliable=>exit2` |
| 308 / `disk_nvme_kernel_faults_308.sh` | `host:mount` | journalctl,dmesg,awk,grep [host] | `journalctl-unusable-and-dmesg-missing-or-unreliable=>exit2` |
| 309 / `disk_remote_storage_kernel_faults_309.sh` | `host:mount` | journalctl,dmesg,findmnt,awk,grep [host] | `required-command-missing-or-kernel-window-unreliable=>exit2` |

任何脚本增删、编号变化、`nsenter` 边界变化、厂商命令来源变化或镜像命令缺少锁定软件包，都会使静态校验失败。
