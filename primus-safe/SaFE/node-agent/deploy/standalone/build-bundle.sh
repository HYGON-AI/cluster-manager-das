#!/usr/bin/env bash

# BEGIN PRIMUS HCU DISPLAY ADAPTER
# Explicit platform selection preserves legacy output; automatic mode detects vendor tools.
_primus_hcu_display() {
    case "${PRIMUS_SAFE_PLATFORM:-auto}" in
        hcu|HCU|hygon) return 0 ;;
        legacy|LEGACY) return 1 ;;
    esac
    if command -v hy-smi >/dev/null 2>&1 || [ -d /opt/hyhal ] || [ -d /opt/dtk ]; then return 0; fi
    if grep -qsx "0x1002" /sys/class/drm/card*/device/vendor; then return 1; fi
    return 0
}
_primus_platform_text() {
    if _primus_hcu_display; then printf '%s' "$2"; else printf '%s' "$1"; fi
}
# END PRIMUS HCU DISPLAY ADAPTER
set -Eeuo pipefail
umask 0027
export LC_ALL=C
export TZ=Asia/Shanghai
readonly HERE="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd -P)"
readonly MODULE_DIR="$(cd -- "${HERE}/../.." && pwd -P)"
readonly BUILD_RECIPE_VERSION="primus-node-agent-build/v3"

# These are portable, overridable defaults rather than cluster-specific image
# digests or filesystem paths. Each selected image is resolved to its local
# immutable content identity below before it participates in the build.
BUILDER_IMAGE=${BUILDER_IMAGE:-golang:1.25.5}
RUNTIME_IMAGE=${RUNTIME_IMAGE:-ubuntu:22.04}
APT_MIRROR=${APT_MIRROR:-http://mirrors.aliyun.com/ubuntu/}
GOPROXY=${GOPROXY:-https://goproxy.cn,direct}
GOSUMDB=${GOSUMDB:-sum.golang.google.cn}
OUTPUT_DIR=${OUTPUT_DIR:-${MODULE_DIR}/build-output}
IMAGE_REPOSITORY=${IMAGE_REPOSITORY:-primus-safe-node-agent}
IMAGE_TAG=${IMAGE_TAG:-v1.0.0}

die() { printf 'build-bundle: %s\n' "$*" >&2; exit 1; }
while (($#)); do
  case "$1" in
    --builder-image) [[ $# -ge 2 ]] || die 'missing value'; BUILDER_IMAGE=$2; shift 2 ;;
    --runtime-image) [[ $# -ge 2 ]] || die 'missing value'; RUNTIME_IMAGE=$2; shift 2 ;;
    --apt-mirror) [[ $# -ge 2 ]] || die 'missing value'; APT_MIRROR=$2; shift 2 ;;
    --output-dir) [[ $# -ge 2 ]] || die 'missing value'; OUTPUT_DIR=$2; shift 2 ;;
    --image-repository) [[ $# -ge 2 ]] || die 'missing value'; IMAGE_REPOSITORY=$2; shift 2 ;;
    -h|--help)
      cat <<EOF
Usage: $0 [--builder-image IMAGE] [--runtime-image IMAGE]
          [--apt-mirror URL] [--output-dir DIR] [--image-repository NAME]
Set IMAGE_TAG to build a different release tag.

The defaults are golang:1.25.5, ubuntu:22.04, the Aliyun Ubuntu mirror,
goproxy.cn, and MODULE_DIR/build-output. Missing base images are pulled
automatically. All values may be overridden for an internal mirror through
these options or environment variables.
EOF
      exit 0
      ;;
    *) die "unknown argument: $1" ;;
  esac
done

for cmd in docker jq sha256sum tar find sort stat base64 awk sed grep wc readlink cp mkdir chmod mktemp mv rm rmdir dirname basename; do
  command -v "${cmd}" >/dev/null 2>&1 || die "required command missing: ${cmd}"
done
[[ -n "${BUILDER_IMAGE}" && "${BUILDER_IMAGE}" != *[[:space:]]* ]] || die 'invalid BUILDER_IMAGE'
[[ -n "${RUNTIME_IMAGE}" && "${RUNTIME_IMAGE}" != *[[:space:]]* ]] || die 'invalid RUNTIME_IMAGE'
[[ "${APT_MIRROR}" =~ ^https?://[A-Za-z0-9._:-]+(/[A-Za-z0-9._-]+)*/$ ]] ||
  die 'APT_MIRROR must be an HTTP(S) archive URL ending in /'
if [[ ! -e "${OUTPUT_DIR}" ]]; then
  mkdir -p -- "${OUTPUT_DIR}" || die "cannot create OUTPUT_DIR: ${OUTPUT_DIR}"
fi
[[ -d "${OUTPUT_DIR}" && ! -L "${OUTPUT_DIR}" && -w "${OUTPUT_DIR}" ]] ||
  die "OUTPUT_DIR must be a real writable directory: ${OUTPUT_DIR}"
OUTPUT_DIR=$(cd -- "${OUTPUT_DIR}" && pwd -P)
[[ "${IMAGE_REPOSITORY}" =~ ^[A-Za-z0-9][A-Za-z0-9._/:_-]+$ ]] || die 'invalid IMAGE_REPOSITORY'

ensure_local_image() {
  local role=$1 ref=$2
  if ! docker image inspect "${ref}" >/dev/null 2>&1; then
    printf 'Base image %s is not local; pulling %s\n' "${role}" "${ref}" >&2
    docker pull "${ref}" || die "cannot load or pull ${role} base image: ${ref}"
  fi
}

immutable_local_ref() {
  local requested=$1 image_id=$2 repo_digest
  if [[ "${requested}" =~ @sha256:[0-9a-f]{64}$ ]]; then
    printf '%s\n' "${requested}"
    return
  fi
  repo_digest=$(docker image inspect "${requested}" \
    --format '{{range .RepoDigests}}{{println .}}{{end}}' | sed -n '1p')
  if [[ "${repo_digest}" =~ ^[^[:space:]@]+@sha256:[0-9a-f]{64}$ ]]; then
    printf '%s\n' "${repo_digest}"
  else
    # docker save/load may legitimately remove RepoDigests. The legacy Docker
    # builder used by this script accepts a local sha256 image ID as FROM.
    printf '%s\n' "${image_id}"
  fi
}

ensure_local_image builder "${BUILDER_IMAGE}"
ensure_local_image runtime "${RUNTIME_IMAGE}"
builder_image_id=$(docker image inspect "${BUILDER_IMAGE}" --format '{{.Id}}')
runtime_image_id=$(docker image inspect "${RUNTIME_IMAGE}" --format '{{.Id}}')
[[ "${builder_image_id}" =~ ^sha256:[0-9a-f]{64}$ ]] || die 'builder image has an invalid local Image ID'
[[ "${runtime_image_id}" =~ ^sha256:[0-9a-f]{64}$ ]] || die 'runtime image has an invalid local Image ID'
builder_build_ref=$(immutable_local_ref "${BUILDER_IMAGE}" "${builder_image_id}")
runtime_build_ref=$(immutable_local_ref "${RUNTIME_IMAGE}" "${runtime_image_id}")

tmp_parent=${TMPDIR:-/tmp}
[[ -d "${tmp_parent}" && ! -L "${tmp_parent}" ]] || die "temporary root must be a real directory: ${tmp_parent}"
tmp_parent=$(cd -- "${tmp_parent}" && pwd -P)
[[ "${tmp_parent}" != / ]] || die 'refusing to use / as the temporary root'
tmp=$(mktemp -d "${tmp_parent}/primus-node-agent-build.XXXXXX")
tmp=$(cd -- "${tmp}" && pwd -P)
[[ "$(dirname -- "${tmp}")" == "${tmp_parent}" && "$(basename -- "${tmp}")" == primus-node-agent-build.* ]] ||
  die "mktemp returned an unexpected directory: ${tmp}"
release_stage=''
cleanup() {
  if [[ -n "${tmp:-}" && -d "${tmp}" && ! -L "${tmp}" &&
        "$(dirname -- "${tmp}")" == "${tmp_parent}" &&
        "$(basename -- "${tmp}")" == primus-node-agent-build.* ]]; then
    rm -rf -- "${tmp}"
  fi
  if [[ -n "${release_stage}" && -d "${release_stage}" &&
        ! -L "${release_stage}" &&
        "$(dirname -- "${release_stage}")" == "${OUTPUT_DIR}" &&
        "$(basename -- "${release_stage}")" == .primus-node-agent-*.build.* ]]; then
    rm -rf -- "${release_stage}"
  fi
}
trap cleanup EXIT

# Resolve packages before deriving the release identity. The resolved base
# image IDs, exact package versions, mirror and recipe all participate in the
# immutable output tag, even when the user supplied convenient mutable tags.
runtime_arch=$(docker image inspect "${runtime_image_id}" --format '{{.Architecture}}')
builder_arch=$(docker image inspect "${builder_image_id}" --format '{{.Architecture}}')
[[ "${runtime_arch}" == "${builder_arch}" ]] || die "builder and runtime images must have the same architecture"
builder_machine=$(docker run --rm --pull=never --network=none --platform linux/x86_64 \
  --entrypoint uname "${builder_image_id}" -m)
[[ "${builder_machine}" == x86_64 ]] || die "builder and runtime images must both use Linux x86-64"
builder_go_version=$(docker run --rm --pull=never --entrypoint /usr/local/go/bin/go \
  "${builder_image_id}" env GOVERSION)
[[ "${builder_go_version}" == go1.25.5 ]] ||
  die "builder image must provide Go 1.25.5; found ${builder_go_version:-unknown}"
runtime_release=$(docker run --rm --pull=never --entrypoint /bin/sh \
  "${runtime_image_id}" -ceu '. /etc/os-release; printf "%s/%s" "$ID" "$VERSION_ID"')
[[ "${runtime_release}" == ubuntu/22.04 ]] ||
  die "runtime image must be Ubuntu 22.04; found ${runtime_release:-unknown}"
docker_version=$(docker version --format '{{.Client.Version}}/{{.Server.Version}}')
runtime_lock="${tmp}/runtime-packages.lock"
docker run --rm --pull=never --network=host \
  --env "APT_MIRROR=${APT_MIRROR}" \
  --volume "${MODULE_DIR}/installer/runtime-packages.txt:/tmp/runtime-packages.txt:ro" \
  --entrypoint /bin/bash "${runtime_image_id}" -ceu '
    sed -i "s|http://archive.ubuntu.com/ubuntu/|${APT_MIRROR%/}/|g; s|http://security.ubuntu.com/ubuntu/|${APT_MIRROR%/}/|g" /etc/apt/sources.list
    # A minimal Ubuntu base may not have a CA bundle yet. Bootstrap only
    # ca-certificates with TLS peer checking disabled; APT still verifies
    # the Ubuntu archive signature. Then repeat the update with normal HTTPS
    # verification before resolving any release package versions.
    apt-get -o Acquire::Check-Valid-Until=false -o Acquire::https::Verify-Peer=false update >/tmp/apt-bootstrap.log 2>&1 || { cat /tmp/apt-bootstrap.log >&2; exit 1; }
    ca_candidate=$(apt-cache policy ca-certificates | sed -n "s/^[[:space:]]*Candidate:[[:space:]]*//p" | head -n1)
    [[ -n "${ca_candidate}" && "${ca_candidate}" != "(none)" && "${ca_candidate}" != *[[:space:]]* ]] || { printf "no unique ca-certificates candidate\n" >&2; exit 1; }
    DEBIAN_FRONTEND=noninteractive apt-get -o Acquire::https::Verify-Peer=false install -y --no-install-recommends "ca-certificates=${ca_candidate}" >/tmp/apt-bootstrap-install.log 2>&1 || { cat /tmp/apt-bootstrap-install.log >&2; exit 1; }
    rm -rf /var/lib/apt/lists/*
    apt-get -o Acquire::Check-Valid-Until=false update >/tmp/apt-update.log 2>&1 || { cat /tmp/apt-update.log >&2; exit 1; }
    while IFS= read -r package; do
      case "${package}" in ""|\#*) continue ;; esac
      [[ "${package}" =~ ^[a-z0-9][a-z0-9+.-]*$ ]] || { printf "invalid package name: %s\\n" "${package}" >&2; exit 1; }
      candidate=$(apt-cache policy "${package}" | sed -n "s/^[[:space:]]*Candidate:[[:space:]]*//p" | head -n1)
      [[ -n "${candidate}" && "${candidate}" != "(none)" && "${candidate}" != *[[:space:]]* ]] || { printf "no unique candidate for %s\\n" "${package}" >&2; exit 1; }
      printf "%s=%s\\n" "${package}" "${candidate}"
    done < /tmp/runtime-packages.txt
  ' > "${runtime_lock}"
[[ -s "${runtime_lock}" ]] || die 'resolved runtime package lock is empty'
[[ $(wc -l < "${runtime_lock}") -eq $(grep -Evc '^[[:space:]]*(#|$)' "${MODULE_DIR}/installer/runtime-packages.txt") ]] || die 'runtime package lock is incomplete'
runtime_lock_sha=$(sha256sum "${runtime_lock}" | awk '{print $1}')

# Build from a canonical staged copy. Generated/runtime files and parent-tree
# content never enter this context; .dockerignore cannot silently make the
# hashed manifest differ from the bytes Docker receives.
stage="${tmp}/context"
mkdir -p "${stage}"
tar -C "${MODULE_DIR}" -cf - \
  --exclude='./.git' --exclude='./.gitignore' --exclude='./.dockerignore' \
  --exclude='./.install' --exclude='./runtime-integrated' --exclude='./charts' --exclude='./docs' --exclude='./logs' \
  --exclude='./logs-integrated' --exclude='./logs-standalong' --exclude='./journals-integrated' \
  --exclude='./deploy/standalone/node-agent.env' --exclude='./deploy/standalone/webhook.env' \
  --exclude='./deploy/standalone/.attempts' --exclude='./deploy/standalone/.rendered' \
  --exclude='./deploy/standalone/.backups' --exclude='./deploy/standalone/.recoveries' \
  --exclude='./deploy/standalone/.repairs' \
  --exclude='./deploy/standalone/build-output' \
  --exclude='./.tmp-gocache' --exclude='./.tmp-gopath' \
  --exclude='*/__pycache__' --exclude='*.pyc' --exclude='*.pyo' . | tar -C "${stage}" -xf -

build_inputs="${stage}/installer/build-inputs.json"
jq -n \
  --arg schemaVersion "${BUILD_RECIPE_VERSION}" \
  --arg builderImageRef "${BUILDER_IMAGE}" --arg builderImageId "${builder_image_id}" \
  --arg runtimeImageRef "${RUNTIME_IMAGE}" --arg runtimeImageId "${runtime_image_id}" \
  --arg aptMirror "${APT_MIRROR}" \
  --arg runtimePackageLockSha256 "${runtime_lock_sha}" --arg targetOS linux --arg targetArch "${builder_arch}" \
  --arg goProxy "${GOPROXY}" --arg goSumDB "${GOSUMDB}" --arg dockerVersion "${docker_version}" \
  '{schemaVersion:$schemaVersion,
    builderImage:{requestedRef:$builderImageRef,imageId:$builderImageId},
    runtimeImage:{requestedRef:$runtimeImageRef,imageId:$runtimeImageId},
    aptMirror:$aptMirror,runtimePackageLockSha256:$runtimePackageLockSha256,
    target:{os:$targetOS,arch:$targetArch},goProxy:$goProxy,goSumDB:$goSumDB,dockerVersion:$dockerVersion}' \
  > "${build_inputs}"

# Manifest rows are: type, octal mode, content SHA-256/symlink target, path.
# Reject control characters so the representation stays unambiguous.
manifest="${tmp}/build-context.manifest.tsv"
(
  cd "${stage}"
  find . -mindepth 1 -print0 | sort -z | while IFS= read -r -d '' path; do
    relative=${path#./}
    [[ "${relative}" != *$'\n'* && "${relative}" != *$'\t'* ]] || die "unsupported control character in context path"
    mode=$(stat -c '%a' -- "${path}")
    if [[ -L "${path}" ]]; then
      target=$(readlink -- "${path}")
      [[ "${target}" != *$'\n'* && "${target}" != *$'\t'* ]] || die "unsupported control character in symlink target"
      printf 'L\t%s\t%s\t%s\n' "${mode}" "${target}" "${relative}"
    elif [[ -f "${path}" ]]; then
      digest=$(sha256sum "${path}" | awk '{print $1}')
      printf 'F\t%s\t%s\t%s\n' "${mode}" "${digest}" "${relative}"
    elif [[ -d "${path}" ]]; then
      printf 'D\t%s\t-\t%s\n' "${mode}" "${relative}"
    else
      die "unsupported build-context file type: ${relative}"
    fi
  done
) > "${manifest}"
context_hash=$(sha256sum "${manifest}" | awk '{print $1}')
build_digest="sha256:${context_hash}"
short=${context_hash:0:12}
version="0.1.0-${short}"
[[ "${IMAGE_TAG}" =~ ^[A-Za-z0-9_][A-Za-z0-9_.-]{0,127}$ ]] || die "invalid IMAGE_TAG"
image_ref="${IMAGE_REPOSITORY}:${IMAGE_TAG}"
image_exists=false
if docker image inspect "${image_ref}" >/dev/null 2>&1; then
  existing_arch=$(docker image inspect "${image_ref}" --format '{{.Architecture}}')
  existing_build=$(docker image inspect "${image_ref}" --format '{{index .Config.Labels "io.primus-safe.node-agent.build-digest"}}')
  existing_source=$(docker image inspect "${image_ref}" --format '{{index .Config.Labels "io.primus-safe.node-agent.source-digest"}}')
  existing_version=$(docker image inspect "${image_ref}" --format '{{index .Config.Labels "org.opencontainers.image.version"}}')
  [[ "${existing_arch}" == "${builder_arch}" && "${existing_build}" == "${build_digest}" &&
     "${existing_source}" == "${build_digest}" && "${existing_version}" == "${version}" ]] ||
    die "release tag exists with a different identity; refusing overwrite: ${image_ref}"
  image_exists=true
fi

if [[ "${image_exists}" == false ]]; then
  [[ "$(docker image inspect "${BUILDER_IMAGE}" --format '{{.Id}}')" == "${builder_image_id}" ]] ||
    die "BUILDER_IMAGE changed while the build was being prepared: ${BUILDER_IMAGE}"
  [[ "$(docker image inspect "${RUNTIME_IMAGE}" --format '{{.Id}}')" == "${runtime_image_id}" ]] ||
    die "RUNTIME_IMAGE changed while the build was being prepared: ${RUNTIME_IMAGE}"
  export DOCKER_BUILDKIT=0
  runtime_lock_b64=$(base64 -w0 "${runtime_lock}")
  docker build --pull=false --network=host \
    --build-arg "BUILDER_IMAGE=${builder_build_ref}" \
    --build-arg "RUNTIME_IMAGE=${runtime_build_ref}" \
    --build-arg "APT_MIRROR=${APT_MIRROR}" \
    --build-arg "GOPROXY=${GOPROXY}" \
    --build-arg "GOSUMDB=${GOSUMDB}" \
    --build-arg "SOURCE_DIGEST=${build_digest}" \
    --build-arg "BUILD_DIGEST=${build_digest}" \
    --build-arg "VERSION=${version}" \
    --build-arg "RUNTIME_PACKAGES_LOCK_B64=${runtime_lock_b64}" \
    -f "${stage}/installer/Dockerfile" -t "${image_ref}" "${stage}"
  [[ "$(docker image inspect "${BUILDER_IMAGE}" --format '{{.Id}}')" == "${builder_image_id}" ]] ||
    die "BUILDER_IMAGE changed during the build: ${BUILDER_IMAGE}"
  [[ "$(docker image inspect "${RUNTIME_IMAGE}" --format '{{.Id}}')" == "${runtime_image_id}" ]] ||
    die "RUNTIME_IMAGE changed during the build: ${RUNTIME_IMAGE}"
else
  printf 'Reusing previously built image with the exact full build identity: %s\n' "${image_ref}" >&2
fi

version_output=$(docker run --rm --entrypoint /opt/primus-safe/node-agent/node_agent "${image_ref}" --version)
[[ "${version_output}" == *"sourceDigest=${build_digest}"* && "${version_output}" == *"buildDigest=${build_digest}"* ]] ||
  die "built binary did not report the expected full source/build digest: ${version_output}"
artifact_base="primus-safe-node-agent-${IMAGE_TAG}"
final_tar_path="${OUTPUT_DIR}/${artifact_base}.tar"
[[ ! -e "${final_tar_path}" ]] || die "refusing to overwrite existing release artifact: ${final_tar_path}"

# Save into a hidden directory on the destination filesystem and publish the
# single tar atomically. Build metadata remains embedded in the image labels and
# binary version output; it is not emitted as separate release files.
release_stage=$(mktemp -d "${OUTPUT_DIR}/.${artifact_base}.build.XXXXXX")
tar_path="${release_stage}/${artifact_base}.tar"
docker save -o "${tar_path}" "${image_ref}"
[[ -s "${tar_path}" && ! -L "${tar_path}" ]] || die 'docker save did not produce a regular nonempty tar'
chmod 0640 "${tar_path}"
[[ ! -e "${final_tar_path}" ]] || die "release publication raced with an existing artifact: ${final_tar_path}"
mv -- "${tar_path}" "${final_tar_path}"
rmdir -- "${release_stage}"
release_stage=''
printf 'Built offline image tar:\n  %s\nImage reference:\n  %s\n' "${final_tar_path}" "${image_ref}"
