# 修改 NHC 过滤规则并更新 Node Agent

这份说明用于只修改 `nhc_result.py` 的情况。基于当前运行的 Node Agent 镜像，只替换这个 Python 文件，其他程序、检测脚本和依赖沿用原镜像。构建时不联网，不需要拉 Ubuntu，也不重新编译 Go。

如果修改了 Go 代码、检测脚本、配置或系统依赖，这套命令不会把那些改动带进去，需要另做完整构建。

下面的命令在 m09r2n09 上执行，按顺序使用同一个 Bash 终端。Node Agent 应已通过页面安装成功。更新时直接升级，不需要先卸载。

## 1. 修改过滤规则

```bash
SRC=/public/home/zhaoyu/zhougf/code/open/cluster-manager-das/primus-safe
MODULE="$SRC/SaFE/node-agent"
OUT=/public/home/zhaoyu/zhougf/safe-images

vim "$MODULE/pkg/monitors/nhc_result.py"
```

常用改法：在 `IGNORE_CODES` 里填写不想上报的故障码；需要按设备或组合条件过滤时，修改 `filter_findings()`，返回要保留上报的条目。

新过滤规则使用 `hcu_*` 故障码和 `HCU0` 等设备名。旧版 `run_nhc` 输出的 `dcu_*` 故障码和 `DCU0` 等设备名在过滤和上报前转换为 HCU 名称，已有的旧格式过滤规则仍可使用。保存到 `run_nhc.log` 的原始输出保持原样，便于排查。

原始输出没有故障时，返回检查通过。原始输出有故障、但全部被过滤时，当前代码返回“全部被过滤”，不会把它当作检测恢复。已有故障不会因为修改这个文件立即消失，要结合后续检测结果处理。

## 2. 确定基础镜像和新版本号

取当前 DaemonSet 使用的镜像作为基础，避免把之前已经更新过的功能换回旧版。

```bash
helm status node-agent -n primus-safe

BASE_IMAGE=$(kubectl get daemonset primus-safe-node-agent -n primus-safe \
  -o jsonpath='{.spec.template.spec.containers[?(@.name=="node-agent")].image}')
BASE_ID=$(docker image inspect "$BASE_IMAGE" --format '{{.Id}}')

TAG="nhc-filter-$(date +%Y%m%d-%H%M%S)"
IMAGE="primus-safe-node-agent:$TAG"
TAR="$OUT/primus-safe-node-agent-$TAG.tar"

printf '基础镜像：%s\n基础 ID：%s\n新镜像：%s\n' "$BASE_IMAGE" "$BASE_ID" "$IMAGE"
```

每次换一个 TAG。不要覆盖 `v1.0.0` 或已部署的 tag，否则节点可能继续使用缓存里的旧镜像。如果本机找不到基础镜像，先导入对应 tar，不要临时换成更旧的基础镜像。

## 3. 增量构建并保存 tar

下面这个括号里的命令遇到错误会停止。构建目录放在 `safe-images` 下，不放进源码目录。

```bash
(
  set -euo pipefail
  test -n "$BASE_ID"
  test ! -e "$TAR"
  if docker image inspect "$IMAGE" >/dev/null 2>&1; then
    echo "新镜像名称已经存在，请更换 TAG"
    exit 1
  fi

  mkdir -p "$OUT"
  WORK=$(mktemp -d "$OUT/.nhc-filter-build.XXXXXX")
  cp "$MODULE/pkg/monitors/nhc_result.py" "$WORK/nhc_result.py"
  FILTER_SHA=$(sha256sum "$WORK/nhc_result.py" | awk '{print $1}')

  cat > "$WORK/Dockerfile" <<'EOF'
ARG BASE_IMAGE
FROM ${BASE_IMAGE}
ARG BASE_IMAGE
ARG NHC_RESULT_SHA256

COPY nhc_result.py /opt/primus-safe/node-agent/nhc_result.py

RUN test "$(sha256sum /opt/primus-safe/node-agent/nhc_result.py | cut -d' ' -f1)" = "${NHC_RESULT_SHA256}" \
 && python3 -c "import ast; ast.parse(open('/opt/primus-safe/node-agent/nhc_result.py', encoding='utf-8').read())"

LABEL io.primus-safe.node-agent.update-scope="nhc-result-only" \
      io.primus-safe.node-agent.base-image="${BASE_IMAGE}" \
      io.primus-safe.node-agent.nhc-result-sha256="${NHC_RESULT_SHA256}"
EOF

  DOCKER_BUILDKIT=0 docker build \
    --pull=false --network=none \
    --build-arg BASE_IMAGE="$BASE_ID" \
    --build-arg NHC_RESULT_SHA256="$FILTER_SHA" \
    -t "$IMAGE" "$WORK"

  docker save -o "$TAR" "$IMAGE"
  cd "$OUT"
  sha256sum "$(basename "$TAR")" > "$(basename "$TAR").sha256"
  printf '镜像：%s\ntar：%s\n构建目录：%s\n' "$IMAGE" "$TAR" "$WORK"
)
```

看到镜像和 tar 路径后再继续。若上一步报错，先解决错误，不要直接执行部署命令。

## 4. 检查镜像里的文件

```bash
sha256sum "$MODULE/pkg/monitors/nhc_result.py"

docker run --rm --network none --entrypoint sha256sum "$IMAGE" \
  /opt/primus-safe/node-agent/nhc_result.py

docker run --rm --network none --entrypoint python3 "$IMAGE" -c \
'import sys; sys.path.insert(0, "/opt/primus-safe/node-agent"); import nhc_result; print(sorted(nhc_result.IGNORE_CODES))'
```

前两条输出的 SHA256 应相同。第三条用于查看 `IGNORE_CODES`；如果改的是 `filter_findings()`，以文件 SHA256 和下一轮实际检测结果为准。

Go 程序的 `--version` 仍是基础镜像中的版本，这是正常的。本次 Python 文件的变化要看镜像 ID 和文件 SHA256。

## 5. 把镜像导入所有目标节点

先确认节点范围。当前集群的安装标签是 `primus-safe.install.cluster=k8s`；其他集群按实际标签修改。

```bash
kubectl get nodes -l primus-safe.install.cluster=k8s -o name
```

以下命令要求目标节点能够读取相同的共享目录，并且当前用户能 SSH 到这些节点、执行 Docker。

```bash
(
  set -euo pipefail
  LOCAL_ID=$(docker image inspect "$IMAGE" --format '{{.Id}}')
  NODES=$(kubectl get nodes -l primus-safe.install.cluster=k8s \
    -o jsonpath='{range .items[*]}{.metadata.name}{"\n"}{end}')
  test -n "$NODES"

  for NODE in $NODES; do
    if [ "$NODE" = "$(hostname -s)" ]; then
      NODE_ID="$LOCAL_ID"
    else
      ssh "$NODE" "docker load -i '$TAR'"
      NODE_ID=$(ssh "$NODE" "docker image inspect '$IMAGE' --format '{{.Id}}'")
    fi
    test "$NODE_ID" = "$LOCAL_ID"
    printf '%s %s\n' "$NODE" "$NODE_ID"
  done
)
```

所有节点的镜像 ID 相同再升级。共享目录里有 tar，不代表各节点的 Docker 已经导入镜像。

## 6. 更新正在运行的 Node Agent

先保存当前配置和 Helm 版本号。回退时使用这里记录的版本号。

```bash
BACKUP="$OUT/node-agent-before-$TAG"
mkdir -m 700 "$BACKUP"
(umask 077; helm get values node-agent -n primus-safe -a -o yaml > "$BACKUP/values.yaml")
helm history node-agent -n primus-safe | tee "$BACKUP/history.txt"

helm upgrade node-agent "$MODULE/charts/node-agent" \
  -n primus-safe \
  --reuse-values \
  --set-string node_agent.image_reference="$IMAGE" \
  --set-string node_agent.image="$IMAGE" \
  --wait --atomic --timeout 10m

kubectl rollout status daemonset/primus-safe-node-agent \
  -n primus-safe --timeout=600s
```

`--reuse-values` 保留原来的节点范围、运行目录、检测周期和安装锁参数。这一步使用的 Chart 应与当前安装配套，不要同时修改 Chart 来测试过滤规则。首次安装仍从页面操作，不要在这条命令里添加 `--install`。

## 7. 确认运行中的 Pod 已更新

```bash
kubectl get pods -n primus-safe \
  -l app.kubernetes.io/name=primus-safe-node-agent -o wide

kubectl get daemonset primus-safe-node-agent -n primus-safe \
  -o jsonpath='{.spec.template.spec.containers[?(@.name=="node-agent")].image}{"\n"}'

for POD in $(kubectl get pods -n primus-safe \
  -l app.kubernetes.io/name=primus-safe-node-agent \
  -o jsonpath='{.items[*].metadata.name}'); do
  echo "$POD"
  kubectl exec -n primus-safe "$POD" -c node-agent -- \
    sha256sum /opt/primus-safe/node-agent/nhc_result.py
done
```

确认所有 Pod Ready、镜像为新 tag、文件 SHA256 与第 4 步一致。然后观察新容器启动后的检测及后续周期结果，NHC 默认每 20 分钟运行一次。

查看 09 节点检测记录：

```bash
cat /public/home/zhaoyu/zhougf/code/node-agent/state/m09r2n09/fsm/211.json
kubectl get node m09r2n09 -o jsonpath='{.status.conditions[?(@.type=="primus-safe.211")]}{"\n"}'
```

## 8. 需要回退时

把下面的数字改成第 6 步记录的升级前 Helm revision：

```bash
helm rollback node-agent 1 -n primus-safe --wait --timeout 10m
```

回退前确认旧镜像仍在各节点上。回退镜像不会自动删除已上报的故障和 taint。

## 9. 下次从页面重新安装时

命令行升级不会自动修改页面模板的默认镜像。重新安装时，在页面 Values 中把这两个字段都改成你要用的版本：

```yaml
node_agent:
  image_reference: primus-safe-node-agent:你的新TAG
  image: primus-safe-node-agent:你的新TAG
```

只改这两个字段，保留页面里的其他配置。

