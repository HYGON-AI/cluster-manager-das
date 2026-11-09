# HCU 设备组件适配

本次源码以 HCU v3.0.0 组件为设备信息来源。2026-10-30 已完成镜像构建及集群升级，结果见文末补充。

## 接口约定

| 用途 | 新接口 |
| --- | --- |
| 设备资源与节点选择标签 | `hygon.com/hcu`、`hygon.com/hcu=true` |
| 设备插件 | `hcu-device-plugin` |
| 节点硬件标签 | `hcu-label-node`，写入 `hygon.com/hcu.name`、`.cu-count`、`.vram`、`.driver-version` |
| 监控采集 | `hcu-exporter`，`metrics` 端口，默认 16080 |
| 利用率、显存 | `hcu_utilizationrate`、`hcu_usedmemory_bytes`、`hcu_memorycap_bytes` |
| 每卡去重 | `node`、`minor_number`、`device_id` |

Robust 的 `templates/hcu-exporter-podscrape.yaml` 按 Pod 标签发现 kube-system 中的 HCU exporter，写入 VictoriaMetrics。SaFE 的独立 Prometheus 配置也改为发现 HCU exporter。Grafana 训练节点面板查询 `hcu_*`，保留原有按卡去重、跨卡汇总及显存容量为正的过滤逻辑。

已静态核对官方镜像 `harbor.sourcefind.cn:5443/hcu/admin/base/hcu-exporter:v3.0.0`（摘要 `sha256:f0830336289bdfb81d5a08dec325fa9033a11c57558cc2410e9fb951c58edb4b`），其中包含面板引用的全部 18 个 HCU 指标及设备标签字符串。镜像静态核对不能代替现场采集验收；硬件、驱动、采集档位及权限仍会影响实际输出。自定义 `METRICS_DEFINE` / `LABEL_DEFINE` 会改变此接口，使用时必须同步调整采集与查询。

## 代码范围

SaFE 的后端资源统计、调度、NodeFlavor 校验、导入集群识别、node-agent、前端资源字段、默认 Helm 值、安装选择器和安装手册均改用 HCU。API 的 `gpu` 字段名保持兼容。旧 Go 符号 `common.HygonDcu` 保留为新常量的源码兼容别名，不表示 Kubernetes 会把旧资源自动转换成 HCU。

Robust 的修改对象为 `/path/to/code/primus-robust`。`INSTALL_SOURCE.md` 和 `install.sh` 均默认指向它。`3rdparty/primus-robust` 按用户要求保留原样；打包或换路径部署时应显式指定已更新的 `ROBUST_SRC`，不要误用旧副本。

该 Robust 目录只包含 Chart，未包含 robust-analyzer 的 Go 源码。本次适配它的 HCU 采集和工作负载资源配置，不修改已有 analyzer 镜像中独立的 AMD `gpu_gfx_activity` / `gpu_used_vram` 聚合逻辑，也不把 HCU 指标伪装为这些语义不同的指标。需要使用 analyzer 的设备聚合页面时，须另外取得对应版本源码适配并验证；SaFE 训练 Grafana 面板直接查询 HCU 指标。

## 后续上线注意事项

1. 使用修改后的源码构建 apiserver、job-manager、resource-manager、webhooks、node-agent 和 Web 镜像。将对应新镜像标签写入部署值后再升级。addon catalog 的默认选择器及安装脚本也已变化，若发布打包了这些脚本的安装镜像，需一并重建。
2. 安排维护窗口，处理旧请求 `hygon.com/dcu` 的任务和旧 NodeFlavor/工作空间。已有 Kubernetes 请求、CR 和 Helm Release 不会随源码变更自动迁移；按校验约束创建/切换 HCU NodeFlavor，再用 HCU 请求重新创建任务，避免在运行任务上直接替换资源键。
3. 迁移旧 HCU 插件、exporter、label 控制器后再启用 HCU 清单。设备插件会竞争设备，HCU/HCU exporter 默认还共用主机端口 16080。安装脚本在 `--install-devices` 下发现旧 HCU DaemonSet 会停止，不会自动删除它们。
4. 部署使用修改后的 `deploy/hygon-devices.yaml`。它包含 HCU 插件、exporter、label 控制器及原现场 RDMA 设备映射；HCU exporter/label 使用独立服务账户及 RBAC 名称。安装脚本等待三个 HCU DaemonSet 和 RDMA 就绪。
5. 升级 Robust Chart 以替换 VMPodScrape，升级 SaFE Chart 以更新 Grafana 面板。若使用独立 HCU Prometheus，另行应用更新后的配置并重载；当前 `install.sh` 不负责这个可选实例。
6. 验收节点 HCU allocatable 数量、`hygon.com/hcu.*` 标签、HCU exporter 就绪、VictoriaMetrics 的 `up{job="hcu-exporter"}` 和三个核心 `hcu_*` 指标，再创建小任务验证调度与页面曲线。

历史 HCU 镜像名、驱动工具、基准测试目录及与此采集接口无关的 HCU 字样不在本次重命名范围。

## 本次验证

- HCU 识别、资源转换、调度相关 Go 测试通过（node-agent/pkg/node、common/pkg/quantity、job-manager/pkg/scheduler 的定向测试）；35 个修改后的 Go 文件通过 gofmt 解析。
- 15 个前端文件通过 Vue 模板编译及 TypeScript 语法检查，未声称完成完整前端构建。
- Robust、SaFE、HCU NodeFlavor 和 node-agent 四份 Chart 离线渲染通过；设备清单/RBAC、采集目标、18 个面板指标、7 个 Shell 文件和手册 19 段 Bash 命令的一致性检查通过。
- 新增 test_hcu_install.py 的 4 项 mock 测试通过，验证 HCU 节点选择器、三个 HCU 组件就绪等待、默认跳过设备安装及旧 HCU 冲突阻断。
- 原有 test_install.py 在改动前基线上即有 7 项失败（共 12 项），涉及旧 fixture 未提供当前所需 helper 以及已变更的安装接口；未将这套旧测试标为通过。本次未扩大范围修复这些既有测试。
- 编译依赖与缓存保存在仓库外的 write/hcu-components-* 审查目录；未运行安装、卸载或 Helm 升级。HCU exporter 实际采集和页面曲线须在后续上线时验收。

## 2026-10-30 构建及部署补充


已构建七个新镜像（四个后端、Web、addon-runner、node-agent），并交付三个官方 HCU v3.0.0 镜像。两个归档及 SHA256/镜像清单位于 `/path/to/image-staging`。

SaFE、SaFE-CR、Robust、node-agent 和页面模板目录的 Helm revision 均已从 1 升至 2。现有服务地址、存储、节点范围、Ray 模板和 node-agent 锁、anchor、运行目录保留。页面内置组件对已有 Release 只关联，因此本次用 Helm 显式升级，再同步 Addon 与模板缓存。

验证通过：HCU 插件/exporter/label 各 2/2 就绪；RDMA 3/3；node-agent 1/1。VictoriaMetrics 与独立 Prometheus 均获得 16 张卡的 HCU 利用率及显存指标，Grafana API 已返回 HCU 查询，页面已提供新 HCU 静态资源。临时 Pod 请求 1 张 `hygon.com/hcu`，PyTorch 实际仅看到 1 张 BW，张量求和结果 16，测试 Pod 已删除。

全量 high 采集 91 项指标时官方 HCU exporter 曾出现 SIGSEGV；现已在源清单和集群中固定为 low + ENABLE_METRICS 的 18 项页面指标。两节点连续验证期间均无重启，详见镜像清单中的 exporterStability。此配置收敛不是对厂商二进制崩溃原因的源码修复。

install.sh、INSTALL_SOURCE.md、IMAGES.txt、主 Chart 默认镜像和页面目录默认镜像已更新。安装手册新增已有集群升级步骤，并补充模板默认值缓存刷新，避免页面使用旧镜像。安装脚本语法、手册 26 段 Bash、4 项 HCU mock、前端相关测试/构建及 node-agent 全模块 Go 测试通过。未自动提交 Git。

审查与回滚材料：/path/to/write/hcu-release-20261030T011451Z。before/ 保存原 Helm values、manifest、history 和原资源，installation-source-before/ 保存安装文件原文。另有两个未运行的 DRA DaemonSet（HCU/HCU，各 desired=0）保留原状；本次已移除旧 dcu-device-plugin、dcu-exporter、dcu-label-node 及旧 exporter Service。

## 显示文案的兼容开关

- Shell 工具默认自动识别设备工具和驱动；可用 `PRIMUS_SAFE_PLATFORM=hcu` 明确选择 HCU 文案，或用 `PRIMUS_SAFE_PLATFORM=amd` 保留原平台文案。该开关只改变显示文字，不改变实际命令、驱动名、环境变量或资源键。
- SaFE Web 和 Lens 默认使用 HCU 显示。直接构建时设置 `VITE_PRIMUS_SAFE_PLATFORM=amd`，或在标准 Docker 构建中传入 `--build-arg VITE_PRIMUS_SAFE_PLATFORM=amd`，可保留原平台显示；增量镜像使用已构建资源的显示设置。
- Grafana Operator Chart 的 `acceleratorPlatform` 默认为 `hcu`；设置为 `amd` 时保留对应互联名称。仪表盘 UID、PromQL 和原有查询标签保持兼容。
