#!/usr/bin/env bash
set -Eeuo pipefail

WORKSPACE="${WORKSPACE:-k8s-k8s-default}"
HOST_PATH="${HOST_PATH:-/public/home}"
MOUNT_PATH="${MOUNT_PATH:-/public/home}"
DOCKER_HOST_PATH="${DOCKER_HOST_PATH:-/data/docker}"
DOCKER_MOUNT_PATH="${DOCKER_MOUNT_PATH:-/data/docker}"

command -v kubectl >/dev/null 2>&1 || {
    echo "ERROR：没有找到 kubectl"
    exit 1
}

command -v jq >/dev/null 2>&1 || {
    echo "ERROR：没有找到 jq"
    exit 1
}

for path in "${HOST_PATH}" "${MOUNT_PATH}" "${DOCKER_HOST_PATH}" "${DOCKER_MOUNT_PATH}"; do
    if [[ "${path}" != /* || "${path}" == "/" ]]; then
        echo "ERROR：HostPath 和挂载路径必须是非根绝对路径：${path}"
        exit 1
    fi
done

if [[ "${MOUNT_PATH}" == "${DOCKER_MOUNT_PATH}" ]]; then
    echo "ERROR：普通存储与 Docker 日志不能使用同一个容器挂载路径"
    exit 1
fi

echo "Kubernetes Context：$(kubectl config current-context)"
echo "Workspace：${WORKSPACE}"
echo "共享目录：${HOST_PATH} -> ${MOUNT_PATH}（读写）"
echo "Docker 日志：${DOCKER_HOST_PATH} -> ${DOCKER_MOUNT_PATH}（只读）"

workspace_json="$(kubectl get workspace "${WORKSPACE}" -o json)"
existing_volumes="$(jq -c '(.spec.volumes // [])' <<<"${workspace_json}")"

desired_volumes="$(
    jq -nc \
        --arg hostPath "${HOST_PATH}" \
        --arg mountPath "${MOUNT_PATH}" \
        --arg dockerHostPath "${DOCKER_HOST_PATH}" \
        --arg dockerMountPath "${DOCKER_MOUNT_PATH}" '
        [
          {
            type: "hostpath",
            hostPath: $hostPath,
            mountPath: $mountPath,
            accessMode: "ReadWriteMany",
            enableUserDir: false
          },
          {
            type: "hostpath",
            hostPath: $dockerHostPath,
            mountPath: $dockerMountPath,
            accessMode: "ReadOnlyMany",
            enableUserDir: false
          }
        ]'
)"

# 同一宿主机路径或容器挂载路径若已绑定到其他位置，拒绝自动覆盖。
conflicts="$(
    jq -nc \
        --argjson existing "${existing_volumes}" \
        --argjson desired "${desired_volumes}" '
        [
          $desired[] as $want
          | $existing[]
          | select(
              (.hostPath == $want.hostPath or .mountPath == $want.mountPath)
              and (
                .type != $want.type
                or .hostPath != $want.hostPath
                or .mountPath != $want.mountPath
                or (.accessMode // "ReadWriteMany") != $want.accessMode
                or (.enableUserDir // false) != $want.enableUserDir
              )
            )
        ]'
)"

if [[ "$(jq 'length' <<<"${conflicts}")" -ne 0 ]]; then
    echo "ERROR：Workspace 存在与目标路径冲突的卷，脚本不会覆盖："
    jq . <<<"${conflicts}"
    exit 1
fi

# 保留已有卷及其 webhook 分配的 id，只追加尚未存在的目标卷。
merged_volumes="$(
    jq -nc \
        --argjson existing "${existing_volumes}" \
        --argjson desired "${desired_volumes}" '
        reduce $desired[] as $want (
          $existing;
          if any(.[];
              .type == $want.type
              and .hostPath == $want.hostPath
              and .mountPath == $want.mountPath
              and (.accessMode // "ReadWriteMany") == $want.accessMode
              and (.enableUserDir // false) == $want.enableUserDir
            )
          then .
          else . + [$want]
          end
        )'
)"

if jq -ne --argjson before "${existing_volumes}" --argjson after "${merged_volumes}" \
    '$before == $after' >/dev/null; then
    echo "Workspace 已经包含全部目标 HostPath，无需重复修改。"
    jq . <<<"${existing_volumes}"
    exit 0
fi

patch_json="$(jq -nc --argjson volumes "${merged_volumes}" '{spec:{volumes:$volumes}}')"

echo "正在进行服务端预检……"

kubectl patch workspace "${WORKSPACE}" \
    --type=merge \
    --dry-run=server \
    -p "${patch_json}" \
    -o json |
    jq '.spec.volumes'

read -r -p "输入 ${WORKSPACE} 确认修改：" confirm

if [[ "${confirm}" != "${WORKSPACE}" ]]; then
    echo "输入不匹配，已取消。"
    exit 1
fi

kubectl patch workspace "${WORKSPACE}" \
    --type=merge \
    -p "${patch_json}"

echo "修改后的卷配置："

kubectl get workspace "${WORKSPACE}" -o json |
    jq '.spec.volumes'

echo "配置完成。之后新创建的训练任务将读写挂载 ${HOST_PATH}，并只读挂载 ${DOCKER_HOST_PATH}。"
echo "已有 PyTorchJob/Pod 不会自动更新，需要停止后重新创建。"
