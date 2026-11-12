# 部署地址与站点限制

优化提交工具不再使用固定的内部站点地址。使用前设置 SAFE_API_URL 和 SAFE_API_KEY。
镜像可以用 --image 指定；也可设置 SAFE_SGLANG_IMAGE、SAFE_VLLM_IMAGE，
或设置 SAFE_IMAGE_PROXY 作为镜像代理前缀。不指定镜像时，由服务端选择默认镜像。

前端构建支持两个可选变量：
- VITE_LOG_DOWNLOAD_DISABLED_HOSTS：禁止下载日志的站点主机名，多个值用逗号分隔。未设置时，以服务端的日志下载开关为准。
- VITE_IMAGE_PASTE_BLOCKED_HOSTS：禁止粘贴转存图片的源站主机名，同时匹配其子域名，多个值用逗号分隔。未设置时不限制源站；浏览器仍会执行跨域检查。

这些是构建时配置，修改后需要重建前端镜像。原部署如果依赖站点限制，请在构建前填写相应主机名。

示例：
    SAFE_API_URL=https://safe.example.com SAFE_API_KEY=... python3 SaFE/scripts/optimize_submit.py --help
    VITE_LOG_DOWNLOAD_DISABLED_HOSTS=private.example.com pnpm build:safe
