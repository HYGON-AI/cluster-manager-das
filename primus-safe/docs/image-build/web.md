# Web 控制台

从 `primus-safe/` 根目录执行。SaFE Helm Chart 会传入 API 和 Grafana 的上游地址，单独构建 SaFE 控制台时用 `Web/Dockerfile.safe`。最后的 `Web` 是构建上下文。构建需要能访问 Node、nginx、npm 和 Alpine 镜像源。

```bash
TAG="$(date +%Y%m%d-%H%M%S)"
IMAGE="primus-safe/safe-web:$TAG"
docker build --build-arg VITE_PRIMUS_SAFE_PLATFORM=hcu \
  -f Web/Dockerfile.safe -t "$IMAGE" Web

docker image inspect "$IMAGE" --format '{{.Id}} {{.Architecture}}'
(
  set -e
  cid=$(docker run -d --rm -p 127.0.0.1::80 "$IMAGE")
  trap 'docker stop "$cid" >/dev/null' EXIT
  addr=$(docker port "$cid" 80/tcp)
  curl --fail --retry 5 --retry-connrefused -sS -o /dev/null "http://$addr/"
  for manual in user operations; do
    for page in index.html index.en.html; do
      curl --fail -sS -o /dev/null "http://$addr/manuals/$manual/$page"
    done
  done
)
```

这一步能查出入口页或帮助文件缺失、权限错误。升级后再用浏览器登录，从两个帮助页面各切换一次中英文。构建时会从当前源码生成手册资源，改内容去 `Web/apps/safe/public/manuals/`。

如果原部署还使用 `/lens/`，按原方式用 `Web/Dockerfile` 构建 SaFE 和 Lens 的合并镜像。部署前核对对应 nginx 配置。首次安装使用 `WEB_IMAGE`，已有 release 更新 `web.image`。
