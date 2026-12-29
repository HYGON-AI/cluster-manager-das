# HCU 组件迁移

本 Chart 默认使用 `hygon.com/hcu` 调度设备工作负载，通过 `templates/hcu-exporter-podscrape.yaml` 采集 kube-system 中 `app.kubernetes.io/name=hcu-exporter` 的 Pod。`deploy/hygon-devices.yaml` 提供 HCU v3.0.0 插件、exporter、label 控制器和原有 RDMA 映射；该文件需单独安装，Helm 不会自动部署 deploy 目录。

HCU 与 HCU exporter 默认共用主机端口 16080，设备插件也不应重复管理相同硬件。应先在维护窗口迁移旧 HCU 组件及旧资源请求，再安装新清单、升级本 Chart，并验收 HCU 标签、资源数量及 VictoriaMetrics 中的 `hcu_*` 指标。

本目录只有 Chart，没有 robust-analyzer 源码。HCU 原始指标可进入 VictoriaMetrics，但现有 analyzer 镜像的 `gpu_gfx_activity` / `gpu_used_vram` 聚合功能还需独立源码适配与验收，不能把采集成功视为该聚合功能已适配。本次没有修改运行集群。

完整变更说明见 Primus-SaFE 的 `SaFE/docs/installation/hcu-components.md`。
