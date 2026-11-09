# 页面部署平台组件

本目录提供 node-agent、training-analysis 和 training-notification 的内置 Helm 模板、受控安装任务和增量构建入口，不依赖旧备份或 `.install` 目录。

## 行为

- 固定 Release/Namespace：node-agent/primus-safe，training-analysis/primus-safe，training-notification/training-notification-system。
- 点击部署时先检查实际 Helm Release。已安装则只关联并读取就绪状态，保留镜像、Values、Secret、副本数和 revision，不执行升级。
- 同名其他 Chart、其他命名空间的实例、没有对应 Release 的同名控制器都会阻止新安装。
- 删除 Addon 记录只解除关联，不卸载基础组件或删除持久数据。安装任务尚未结束时先等待其完成。
- 安装失败保留 Job、日志和 Helm 状态，不自动反复安装，也不强制接管现有资源。

## 首次安装条件

目标集群应已安装 SaFE 核心服务，并有 primus-safe 命名空间、primus-safe-resource-manager Deployment 和相应 ServiceAccount 权限。导入集群的新安装需要开启 allowClusterResourceMutation。页面点击部署后，API 为该 Addon 写入 primus-safe.hygon.com/manual-platform-install=true，表示只授权这一个内置组件。无需开启用于默认插件自动接管的 manageAddons；只读关联已有 Release 不要求开启这些写入权限。

旧 API 创建的失败记录可在更新 API 后重新点击部署，API 只补充授权注解，不覆盖 Values 或创建重复记录。也可由管理员对指定 Addon 显式添加同名注解。只读集群即使添加该注解也不能安装。

node-agent 调用原 integrated 安装脚本，执行 resource-manager canary、镜像逐节点验证和模式锁检查；不跳过验证，也不自动覆盖父组件策略。模板的 installer.selector、installer.runtimeRoot 和 RDMA 资源名应按实际环境填写；runtimeRoot 是共享存储上的专用 node-agent 目录。

training-analysis 需要 Robust Analyzer 就绪。training-notification 需要分析事件 CRD。机器人地址、密码、订阅等配置保持原有管理方式，安装器不生成或轮换它们。

Chart 随 resource-manager 和 addon-runner 镜像打包。新安装任务镜像通过主 Chart 的 resource_manager.addon_runner_image 指定。离线环境须把该镜像及三个组件镜像导入 kubelet 使用的运行时。

## 构建及更新

在 primus-safe 源码根目录设置 SRC，然后执行：

```bash
TAG=oneclick-20261023
bash "$SRC/SaFE/addons/build-incremental.sh" "$TAG"
```

如果 API、resource-manager 和 addon-runner 已构建成功，只补建 Web：

```bash
bash "$SRC/SaFE/addons/build-incremental.sh" "$TAG" --web-only
```

前端测试通过 `pnpm --filter ./apps/safe exec vitest run ...` 执行，避免 pnpm 把 `--run` 解析成自身选项。

构建会优先复用本机 Go 1.25.5、Node 22 缓存镜像及现有运行时镜像，仅替换两个 Go 二进制和 SaFE 前端；另构建包含受控安装脚本的 addon-runner。Go 缓存保存在 primus-addon-gomod/primus-addon-gobuild Docker 卷中。构建脚本不会操作 Kubernetes。

把以下四个镜像导入全部可调度节点：

- primus-safe/apiserver:oneclick-20261023
- primus-safe/resource-manager:oneclick-20261023
- primus-safe/safe-web:oneclick-20261023
- primus-safe/addon-runner:oneclick-20261023

现有环境更新：

```bash
helm upgrade primus-safe "$SRC/SaFE/charts/primus-safe" \
  -n primus-safe --reuse-values --no-hooks \
  --set-string apiserver.image="primus-safe/apiserver:$TAG" \
  --set-string resource_manager.image="primus-safe/resource-manager:$TAG" \
  --set-string resource_manager.addon_runner_image="primus-safe/addon-runner:$TAG" \
  --set-string web.image="primus-safe/safe-web:$TAG" \
  --wait --timeout 20m

helm upgrade --install primus-safe-platform-addons \
  "$SRC/SaFE/addons/catalog" -n primus-safe --wait --timeout 5m
```

第二条命令只注册三个模板，不会部署、升级或卸载三个组件。刷新 /addontemplate?type=helm 后点击部署；已有组件应关联为 deployed，原 Helm revision 不变。状态提示包含失败原因和安装 Job 名称，Job 位于目标集群的 primus-safe 命名空间。
