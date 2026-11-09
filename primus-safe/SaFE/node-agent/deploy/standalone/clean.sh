kubectl create -f - <<'EOF'
apiVersion: v1
kind: Pod
metadata:
  name: primus-node-agent-state-reset
  namespace: primus-safe
spec:
  restartPolicy: Never
  nodeName: m09r2n09
  tolerations:
    - operator: Exists
  containers:
    - name: reset
      image: primus-safe/node-agent:sha256-82b9e89fc0e4
      imagePullPolicy: IfNotPresent
      securityContext:
        privileged: true
        runAsUser: 0
      command: ["/bin/bash", "-ceu", "--"]
      args:
        - |
          state_root=/state
          nodes=(m09r2n09 m09r2n10 m09r2n11)

          [[ -d "$state_root" && ! -L "$state_root" ]]

          for node in "${nodes[@]}"; do
            target="${state_root}/${node}"

            [[ -d "$target" && ! -L "$target" ]] || {
              echo "目标缺失或类型异常：$target" >&2
              exit 10
            }

            resolved=$(readlink -f -- "$target")
            [[ "$resolved" == "${state_root}/${node}" ]] || {
              echo "路径解析异常：$target -> $resolved" >&2
              exit 11
            }

            if find "$target" -xdev -type l -print -quit | grep -q .; then
              echo "发现符号链接，拒绝清理：$target" >&2
              exit 12
            fi

            du -sh -- "$target"
          done

          for node in "${nodes[@]}"; do
            target="${state_root}/${node}"
            find "$target" -xdev -depth -mindepth 1 -delete
            rmdir -- "$target"
            echo "已删除：$target"
          done

          echo "三节点旧状态清理完成"
      volumeMounts:
        - name: state
          mountPath: /state
  volumes:
    - name: state
      hostPath:
        path: /path/to/code/primus-safe/SaFE/node-agent/logs-integrated
        type: Directory
EOF
