# PrimusBench 独立目录配置

训练脚本按 `examples/**/train_*.sh` 自动发现，不固定数量。

三个共享目录互为同级，不再要求把训练手册和 PrimusBench 放在训练代码内部：

```text
/path/to/code/bench_check/
├── Megatron-LM-das/       # pretrain_gpt.py、requirements、3rdparty
├── train-cookbook-das/    # docs/model-framework/megatron/BW1000
└── primusbench/           # examples、hcu、tools、generated
```

在 `primus-safe/SaFE/bootstrap/install.sh` 顶部填写 `BENCH_CHECK_ROOT`，或分别填写
`MEGATRON_SRC`、`COOKBOOK_SRC`、`PRIMUSBENCH_SRC`。这些配置均支持同名环境变量覆盖。
`MODEL_CODE` 作为 `MEGATRON_SRC` 的旧环境变量别名保留。

直接运行 examples 中的脚本时，默认使用同级 `Megatron-LM-das`。自定义目录时，
先导出 `MEGATRON_SRC` 或 `MEGATRON_PATH`；脚本仍需按原要求提供资源拓扑和数据路径。

先完成 `Megatron-LM-das` 的固定版本子模块初始化：

```bash
git -C /path/to/code/bench_check/Megatron-LM-das submodule update --init --recursive
```

修改训练脚本或手册目录后，重新生成模型目录与性能参考：

```bash
export BENCH_CHECK_ROOT=/path/to/code/bench_check
export MEGATRON_SRC="$BENCH_CHECK_ROOT/Megatron-LM-das"
export COOKBOOK_SRC="$BENCH_CHECK_ROOT/train-cookbook-das"
export PRIMUSBENCH_SRC="$BENCH_CHECK_ROOT/primusbench"

python3 "$PRIMUSBENCH_SRC/tools/generate_metadata.py" "$PRIMUSBENCH_SRC" \
  --cookbook-root "$COOKBOOK_SRC" --output-dir "$PRIMUSBENCH_SRC/generated"
```

安装脚本会检查模型目录中的脚本、手册引用和 sourceRevision，读取所选目录的原始字节计算
SHA256，并同时传入 Helm 的目录内容与校验值。无需手工复制 SHA256。可以先运行 `bash install.sh --check-primusbench-paths` 单独验证路径与目录，不访问或修改集群。

新手册不含旧版性能数值表时，生成的目录不会虚构吞吐量基线，模型仍可运行但性能结果可能没有评分。

Job Manager 将三个目录分别只读挂载到 `/opt/Megatron-LM-das`、
`/opt/train-cookbook-das`、`/opt/primusbench-source`。训练脚本读取后者的 `examples`；
数据集扩展从 `Megatron-LM-das/3rdparty/Megatron-LM/megatron/core/datasets` 复制到
每个 Pod 独立的可写目录编译，不修改共享源码。

既有集群需要发布包含独立目录支持的 Job Manager 镜像，并更新 Helm 发布中的
`primusbench.modelCode.hostPath`、`primusbench.source.hostPath`、`primusbench.cookbook.hostPath`、
`primusbench.catalogJSON` 和 `primusbench.catalogSha256`。安装器对已部署的 Helm 发布默认复用，
不会自动升级已有发布。仅修改宿主机文件不会替换正在运行的 Job Manager 二进制。
