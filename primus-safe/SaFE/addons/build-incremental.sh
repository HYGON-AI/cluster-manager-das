#!/usr/bin/env bash
# Reuse existing runtimes; compile only the changed Go binaries and SaFE UI.
set -Eeuo pipefail
HERE=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd -P)
SRC=$(cd "$HERE/../.." && pwd -P)
BASE=$(cd "$SRC/../.." && pwd -P)
ANALYSIS_SRC=${ANALYSIS_SRC:-$BASE/code/log_analysis/training-analysis}
NOTIFICATION_SRC=${NOTIFICATION_SRC:-$BASE/code/log_analysis/training-notification}
TAG=${1:-oneclick-20261023}
MODE=${2:-all}
[[ "$MODE" == all || "$MODE" == --web-only ]] || { echo "Usage: $0 [TAG] [--web-only]" >&2; exit 2; }
GO_IMAGE=${GO_IMAGE:-golang:1.25.5}
NODE_IMAGE=${NODE_IMAGE:-node:22-alpine}
API_BASE=${API_BASE:-primus-safe/apiserver:bench-status-20261021-190655}
RM_BASE=${RM_BASE:-primus-safe/resource-manager:primusbench-fix-20261021-154539}
WEB_BASE=${WEB_BASE:-primus-safe/safe-web:zh-reviewed-20261028}
HOOK_BASE=${HOOK_BASE:-primus-safe/hook-tools:ssh-opensearch-20261022}
# Legacy Docker builds leave reusable builder images without tags.
# Resolve a matching cached toolchain before requesting a network pull.
cached_toolchain() {
  python3 - "$1" <<'PYCODE'
import subprocess,json,sys
ids=list(dict.fromkeys(subprocess.check_output(['docker','images','-aq'],text=True).split()))
items=json.loads(subprocess.check_output(['docker','inspect',*ids],text=True)) if ids else []
key,want=('GOLANG_VERSION','1.25.5') if sys.argv[1]=='go' else ('NODE_VERSION','22.')
valid=[]
for image in items:
 env=dict(x.split('=',1) for x in image.get('Config',{}).get('Env',[]) if '=' in x)
 version=env.get(key,'')
 if (version==want if key=='GOLANG_VERSION' else version.startswith(want)):
  valid.append(image)
if not valid:sys.exit('No cached toolchain; docker pull golang:1.25.5 and node:22-alpine first')
print(min(valid,key=lambda x:x.get('Size',0))['Id'])
PYCODE
}
if [[ "$MODE" == all ]] && ! docker image inspect "$GO_IMAGE" >/dev/null 2>&1; then GO_IMAGE=$(cached_toolchain go); fi
if ! docker image inspect "$NODE_IMAGE" >/dev/null 2>&1; then NODE_IMAGE=$(cached_toolchain node); fi
printf 'Build toolchains: Go=%s Node=%s\n' "$GO_IMAGE" "$NODE_IMAGE"
REQUIRED_IMAGES=("$WEB_BASE" "$NODE_IMAGE")
if [[ "$MODE" == all ]]; then REQUIRED_IMAGES+=("$API_BASE" "$RM_BASE" "$HOOK_BASE" "$GO_IMAGE"); fi
for image in "${REQUIRED_IMAGES[@]}"; do docker image inspect "$image" >/dev/null || { echo "Required build/runtime image unavailable: $image" >&2; exit 1; }; done
BUILD=$(mktemp -d "${TMPDIR:-/tmp}/primus-addon-build.XXXXXXXX")
# Keep the context if a build fails, to make diagnosis possible.
trap 'echo "Build workspace: $BUILD"' EXIT
if [[ "$MODE" == all ]]; then
mkdir -p "$BUILD/out" "$BUILD/bundle/charts" "$BUILD/bundle/node-agent"
cp -a "$SRC/SaFE/node-agent/charts/node-agent" "$BUILD/bundle/charts/node-agent"
cp -a "$ANALYSIS_SRC/charts/training-analysis" "$BUILD/bundle/charts/training-analysis"
cp -a "$NOTIFICATION_SRC/charts/training-notification" "$BUILD/bundle/charts/training-notification"
for dir in deploy hack config charts; do cp -a "$SRC/SaFE/node-agent/$dir" "$BUILD/bundle/node-agent/$dir"; done
mkdir -p "$BUILD/bundle/node-agent/pkg/monitors"
cp -a "$SRC/SaFE/node-agent/pkg/monitors/scripts" "$BUILD/bundle/node-agent/pkg/monitors/scripts"
cp "$SRC/SaFE/node-agent/pkg/monitors/nhc_result.py" "$BUILD/bundle/node-agent/pkg/monitors/"
mkdir -p "$BUILD/bundle/node-agent/docs" "$BUILD/bundle/node-agent/installer"
cp "$SRC/SaFE/node-agent/docs/script-runtime-contract.json" "$BUILD/bundle/node-agent/docs/"
cp "$SRC/SaFE/node-agent/installer/runtime-packages.txt" "$BUILD/bundle/node-agent/installer/"
cp "$HERE/install-builtin.sh" "$BUILD/bundle/install-builtin.sh"
# Go module/build volumes persist between runs for incremental compilation.
docker run --rm --network=host \
  -e GOMAXPROCS=2 -e GOFLAGS=-p=2 -e GOPROXY="${GOPROXY:-https://goproxy.cn,direct}" -e CGO_ENABLED=0 \
  -e GOCACHE=/cache/build -e GOMODCACHE=/cache/mod \
  -v primus-addon-gobuild:/cache/build -v primus-addon-gomod:/cache/mod \
  -v "$SRC/SaFE:/src:ro" -v "$BUILD/out:/out" -w /src \
  "$GO_IMAGE" sh -ec '
    go test ./common/pkg/utils -run Builtin
    go test ./resource-manager/pkg/resource -run Builtin
    go test ./apiserver/pkg/handlers/resources -run "GenerateAddon|Builtin"
    go build -trimpath -o /out/apiserver ./apiserver/cmd/main.go
    go build -trimpath -o /out/resource_manager ./resource-manager/cmd/main.go
  '
DOCKER_BUILDKIT=0 docker build --pull=false --network=host \
  --build-arg BASE_IMAGE="$API_BASE" --build-arg BINARY=apiserver --build-arg APP_HOME=/opt/primus-safe/apiserver \
  -f "$HERE/Dockerfile.backend-incremental" -t "primus-safe/apiserver:$TAG" "$BUILD"
DOCKER_BUILDKIT=0 docker build --pull=false --network=host \
  --build-arg BASE_IMAGE="$RM_BASE" --build-arg BINARY=resource_manager --build-arg APP_HOME=/opt/primus-safe/resource-manager \
  -f "$HERE/Dockerfile.backend-incremental" -t "primus-safe/resource-manager:$TAG" "$BUILD"
DOCKER_BUILDKIT=0 docker build --pull=false --network=host \
  --build-arg BASE_IMAGE="$HOOK_BASE" \
  --build-arg APK_MIRROR="${APK_MIRROR:-}" \
  --build-arg TARGETARCH="$(docker image inspect "$HOOK_BASE" --format '{{.Architecture}}')" \
  -f "$HERE/Dockerfile.runner" -t "primus-safe/addon-runner:$TAG" "$BUILD"
fi
# Reuse the existing workspace and pnpm store. Only the SaFE app is rebuilt;
# the existing runtime retains the Lens UI and nginx configuration.
docker run --rm --network=host \
  -v "$SRC/Web:/workspace" -w /workspace \
  "$NODE_IMAGE" sh -ec '
    corepack enable
    corepack prepare pnpm@8.15.6 --activate
    pnpm install --frozen-lockfile
    pnpm --filter ./apps/safe exec vitest run src/pages/AddonTemp/Components/DeployDialog.test.ts src/i18n/reviewedMessages.test.ts
    pnpm --filter ./apps/safe run build
  '
mkdir -p "$BUILD/web"
cp -a "$SRC/Web/apps/safe/dist" "$BUILD/web/dist"
DOCKER_BUILDKIT=0 docker build --pull=false \
  --build-arg BASE_IMAGE="$WEB_BASE" \
  -f "$HERE/Dockerfile.web-incremental" -t "primus-safe/safe-web:$TAG" "$BUILD/web"
printf 'Build completed: tag=%s mode=%s. No cluster changes were made.\n' "$TAG" "$MODE"
