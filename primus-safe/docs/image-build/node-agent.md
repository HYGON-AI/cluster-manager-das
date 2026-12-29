# node-agent

从 `primus-safe/` 根目录执行。打包脚本会固定基础镜像、核对运行包版本、跑 Go 测试，并生成 `primus-safe-node-agent:v1.0.0` 镜像和离线 tar。构建机要有 Docker、`jq` 和 GNU Coreutils，能访问 Ubuntu 软件包源和 Go 代理。

```bash
OUT_DIR="$(mktemp -d "$PWD/node-agent-build.XXXXXXXX")"
bash SaFE/node-agent/deploy/standalone/build-bundle.sh \
  --builder-image golang:1.25.5 \
  --runtime-image ubuntu:22.04 \
  --output-dir "$OUT_DIR"
ls -lh "$OUT_DIR"
```

有内网 Ubuntu 源时加 `--apt-mirror`，URL 要以 `/` 结尾。源里要有 `SaFE/node-agent/installer/runtime-packages.txt` 锁定的版本。Go 源用 `GOPROXY` 和 `GOSUMDB` 覆盖。基础镜像也可以先用 `docker load` 导入。

从脚本最后的 `Image reference` 复制完整镜像名。`IMAGE` 是该行打印的内容。

```bash
read -r -p "Image reference: " IMAGE
docker run --rm --entrypoint /opt/primus-safe/node-agent/node_agent "$IMAGE" --version
docker image inspect "$IMAGE" --format '{{.Id}} {{.Architecture}}'
```

集成部署使用 `AGENT_IMAGE` 或页面中 node-agent 模板的镜像字段。更新镜像内容时使用新的 `IMAGE_TAG`。离线时把镜像归档加载到符合 SaFE 部署条件的节点，安装时填写归档包含的镜像名和标签。独立部署使用 [node-agent 独立部署手册](../../SaFE/node-agent/deploy/standalone/README.md)。
