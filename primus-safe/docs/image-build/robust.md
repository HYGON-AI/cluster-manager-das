# Primus Robust

仓库内的 `3rdparty/primus-robust/` 提供 Helm Chart、配置和 Grafana 面板。Robust 的运行镜像从现场配置的镜像仓库或离线包获取。改 Chart 或面板时，验证并重新交付 Chart 即可。

从 `primus-safe/` 根目录执行。若 Chart 依赖还没下载，先按 `Chart.lock` 配好 Helm 仓库，再运行 `helm dependency build 3rdparty/primus-robust`。

```bash
CHART=3rdparty/primus-robust
helm lint "$CHART"
RENDERED="$(mktemp)"
helm template primus-robust "$CHART" -n primus-robust > "$RENDERED"
awk '/^[[:space:]]*image:[[:space:]]/ {print $2}' "$RENDERED" | tr -d "\"'" | sort -u
rm -f "$RENDERED"
```

正式交付时渲染命令也要带上现场的 `-f` 和 `--set` 参数。根据渲染结果按[外部镜像](external-images.md)准备离线包。OpenSearch Operator 及其他单独安装的依赖，还要看[安装手册](../../INSTALL_SOURCE.md)。
