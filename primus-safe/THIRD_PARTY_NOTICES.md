# Third-party notices and provenance / 第三方来源与许可登记

This register accompanies the code; it does not relicense third-party materials or
certify permission for pending components. 原 Copyright、LICENSE、NOTICE、聚合许可及
固定子模块中的声明均保留。主仓库的 Apache-2.0 不覆盖文图的 CC-BY-4.0 或组件独立条款。

## 已确认的项目与版本证据

| 本地路径 | 已有来源证据及固定版本 | 许可与处理 |
| --- | --- | --- |
| 主仓库上游 | Advanced Micro Devices / Primus-SaFE，main，`96275cea7ad9eddc91b852400c34275101f2d34c` | 代码/数据 Apache-2.0；上游文图 CC-BY-4.0。保留根 LICENSE，补齐 APACHE-2.0.txt。 |
| `3rdparty/Megatron-LM-das` | https://github.com/HYGON-AI/Megatron-LM-das.git ，`core_v0.18.2`，`52b4450c3ea3031615aa1e324334c5268a2ee6a7` | 保留组件 LICENSE 与 THIRD_PARTY_NOTICES.md，包含 NVIDIA BSD 风格条款及其他范围；内部依赖另核对。 |
| `3rdparty/train-cookbook-das` | https://github.com/HYGON-AI/train-cookbook-das.git ，main，`d46ae0ef4d821d6ecaa68a6f0ceb40ec3c00deb0` | 组件 LICENSE 为 MIT；保留版权及许可全文。 |
| `3rdparty/training-operator` | README/go.mod 指向 https://github.com/kubeflow/training-operator | 保留 Apache-2.0 LICENSE 及 third_party/library/license.txt 等依赖许可；复制源码精确 Commit 尚待确认，不能用镜像标签替代源码证据。 |
| `SaFE/charts/kuberay-operator-patches/v1.4.2` | https://github.com/ray-project/kuberay ，v1.4.2，`34ea80e0f51f80fb092cdc17ca75d4139449edef`，见原有 README | 保留 LICENSE.kuberay 与补丁来源、构建说明。压缩 Chart 还需完成内容许可核对。 |

## 按组件保留的待核对事项

| 组件 | 当前证据与仍需补充的材料 |
| --- | --- |
| `3rdparty/primus-robust` | 已登记各子 Chart 的名称、版本、sources/home 和现存许可路径；还需原始仓库、固定源码版本、本地修改归属及各嵌套组件再分发结论。 |
| `3rdparty/primusbench` | 需确认 examples、hcu、tools 等脚本的来源与原创/改编边界、适用许可及生成模板来源。 |
| `3rdparty/training-analysis`、`3rdparty/training-notification` | 独立 Addon；需项目负责人确认原创归属、外部引用、许可及可追溯版本。本登记不擅自添加 HYGON 原创版权。 |
| `3rdparty/hcu` | 设备清单需确认供应方、固定版本及授权。 |
| `Bench/preflight/install/libbnxt_re-234.0.154.0.tar` | 文件名不足以证明源码来源；补供应方、源码下载/版本与分发许可，保留归档内部声明。 |
| Crunchy PGO 嵌套 Chart | `3rdparty/primus-robust/charts/primus-robust-pgo/charts/pgo/LICENSE.txt` 是产品使用条款。需确认 Chart、镜像/容器的使用和再分发权限；不因 PostgreSQL 开源而改写产品许可。 |
| `hashicorp/golang-lru` | training-operator 聚合许可包含 MPL-2.0；需锁定实际版本、依赖方式和准入结论。其 Secondary Licenses 段落提及 GPL，不代表已确认存在独立 GPL 组件。 |

## 文件级证据与修改范围

[third_party/provenance.json](third_party/provenance.json) 保存组件状态、子 Chart
metadata、现存许可文件及主仓库内第三方文件 SHA-256 清单。清单哈希只标识当前交付文件，
不冒充外部仓库 Commit，也不代替许可批准。子模块只登记主仓库 Gitlink，不收录脏工作区。
上述有来源证据的组件保持其原许可；来源未明的项目维持待核对，禁止按目录名推断 HYGON 原创。
未修改的第三方文件和生成产物不批量插入 HYGON/SPDX 文件头。生成声明有疑问的文件
保留到生成器/模板核实后再处置。没有变更 Git 历史、子模块指针、依赖版本或运行逻辑。

## 2026-11-05 本地示例修正补记

修正 COCO 下载重试分支缺少 time 导入的问题，清理8个 GPT3/Mixtral 训练示例中禁用参数注释的末尾反斜杠。未更改启用的训练参数、第三方声明或许可。对应文件哈希已同步到 third_party/provenance.json；原有来源及许可待核对事项不因此闭合。
