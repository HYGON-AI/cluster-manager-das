# Plan: PostTrain 使用用户输入的绝对数据集路径

_范围根据用户最新说明重新收敛：集群使用共享存储，路径权限、挂载根和 API 文件探测不在本次改造范围内。_

## 目标

SFT 和 RL 创建任务时，数据集来源支持两种模式：

- `registered`：继续从 Dataset 数据库选择数据集，保持现有 `resolveDatasetPath` 流程。
- `path`：用户输入 Linux/POSIX 绝对路径，后端直接把它作为训练入口的 `datasetPath`。

路径模式不创建 Dataset 数据库记录，也不在 API 侧检查文件是否存在、是否为目录或数据格式；训练任务原有入口继续负责这些校验。

## 实现范围

1. **请求结构**
   - SFT/RL 请求增加 `datasetSource: registered|path` 和 `datasetPath`。
   - `datasetSource=registered` 时要求 `datasetId`，继续调用 `resolveDatasetPath(ctx, datasetId, workspace)`。
   - `datasetSource=path` 时要求非空 POSIX 绝对路径，直接使用该值，不调用 Dataset 查询；只做空值、来源匹配和基本路径格式校验。
   - 为兼容旧调用，省略 `datasetSource` 且提供 `datasetId` 时按 `registered` 处理。

2. **后端训练入口**
   - 修改 `SaFE/apiserver/pkg/handlers/model-handlers/rl.go` 和 `sft.go` 的数据集路径分支。
   - 两种来源最终都写入现有 `RlEntrypointConfig.DatasetPath` 或 `EntrypointConfig.DatasetPath`。
   - 不改训练脚本的数据校验、Parquet/JSONL 解析和文件检查逻辑。
   - 请求中的 `datasetPath` 不经过额外的路径存在性或内容解析；训练任务继续按现有方式执行。

3. **前端交互**
   - 修改实际使用的 `Web/apps/safe/src/pages/ModelSquare/Components/CreateTrainingDialog.vue`。
   - SFT/RL 各增加来源切换：Registered / Absolute path。
   - Registered 模式显示现有下拉框；Path 模式显示文本输入框。
   - 只有 Registered 模式加载 Dataset 列表；Path 模式不依赖 `/api/v1/datasets` 路由。配置初始化时 Dataset 列表失败不阻塞表单，切换回 Registered 时再提示加载错误。
   - 提交时按来源发送 `datasetId` 或 `datasetPath`，并发送 `datasetSource`。
   - 更新 `Web/apps/safe/src/services/sft/types.ts` 和 `rl/types.ts` 的请求类型。
   - `CreateSftDialog.vue` 已确认是陈旧重复组件；仅当构建配置实际包含它时才同步，否则不作为运行时调用点。

4. **PostTrain 记录**
   - 不新增 Dataset 表记录，不改数据库表结构。
   - Registered 模式沿用现有 Dataset ID 和名称。
   - Path 模式保持 `datasetId` 为空，`datasetName` 使用输入的绝对路径，便于历史记录显示。
   - 参数快照在现有训练参数顶层增加 `datasetSource` 和 `datasetPath`，不改变已有摘要字段位置。
   - 列表/详情如需区分来源，增加 `datasetSource` 和可选 `datasetPath` 响应字段；旧记录按 `datasetId` 是否为空兼容推断。

## 验证

- 后端测试覆盖 registered/path 分支、缺字段、来源错配、非绝对路径和旧请求兼容。
- 前端测试覆盖来源切换、路径输入、Dataset 列表延迟加载和提交 payload。
- SFT/RL 入口测试确认 path 模式传入的值原样到达 `DatasetPath`，既有训练数据校验继续执行。
- 运行相关 Go 测试和前端类型检查；不进行 API 文件存在性或数据内容检查。

## 明确不做

- 不新增路径权限、Workspace ownership、RBAC、挂载根或 RWX 检查。
- 不修改 Dataset API、下载同步功能或数据库表结构。
- 不把绝对路径注册为 Dataset。
- 不改变训练任务自身的数据格式和文件校验逻辑。
