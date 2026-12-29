# 远端实施基线（2026-08-11）

- 远端仓库：`/path/to/code/primus-safe`
- 分支：`main`
- HEAD：`6e978cc72d81ca0f292a3818e916a714a8845839`
- 工作树：dirty，所有已有未提交修改均视为用户资产，不得 reset、checkout或覆盖。
- 权威检测目录：`SaFE/node-agent/pkg/monitors/scripts`
- 权威集合：59个编号检查脚本（GPU 001–015、网络101–125、系统201–210、磁盘301–309）及 `run_all.sh`。
- 完整下载基线：本地工作区 `remote-node-agent-edit/remote`，仅作为实施对照。

冻结或复核基线时在远端仓库根目录生成新的校验清单，不在文档中嵌入凭据：

```bash
cd /path/to/code/primus-safe
git branch --show-current
git rev-parse HEAD
git status --short

find SaFE/node-agent/pkg/monitors/scripts -maxdepth 1 -type f -print0 \
  | sort -z \
  | xargs -0 sha256sum \
  > /tmp/primus-node-agent-scripts.sha256

sha256sum \
  SaFE/node-agent/charts/node-agent/templates/config.yaml \
  SaFE/charts/primus-safe/templates/configmap/fault.yaml \
  > /tmp/primus-node-agent-config.sha256
```

校验清单只包含相对/明确文件路径和hash，不应记录SSH密码、Token、Webhook密钥、ServiceAccount凭据或环境变量。
