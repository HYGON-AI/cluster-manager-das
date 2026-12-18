# HCU 设备组件

`3rdparty/hcu/` 放了设备插件、节点标签、监控 exporter 和 DRA Driver 的部署 YAML。这些镜像需要从发布仓库或供应方离线包获取，选型时核对集群使用的 DTK、设备插件和资源暴露模式。

从 `primus-safe/` 根目录看当前引用。

```bash
awk '/^[[:space:]]*(-[[:space:]]+)?image:[[:space:]]/ {
  sub(/^.*image:[[:space:]]+/, ""); gsub(/"/, ""); print
}' 3rdparty/hcu/*.yaml | sort -u
```

按实际要部署的 YAML 取镜像，命令见[外部镜像](external-images.md)。设备插件和 DRA 的启用方式按现场配置选择，镜像清单本身不决定两者是否同时部署。
