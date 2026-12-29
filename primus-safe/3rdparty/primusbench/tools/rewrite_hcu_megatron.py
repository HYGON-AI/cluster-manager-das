#!/usr/bin/env python3
"""Rewrite Megatron-LM-das train examples for guided fixed torchrun execution.

The transformation is intentionally narrow and idempotent. Run it against a
review copy first; pass ``--apply`` only after reviewing the unified diff.
"""

from __future__ import annotations

import argparse
import difflib
import re
import shutil
import subprocess
import sys
from datetime import datetime, timezone
from pathlib import Path


MARKER = "# PRIMUSBENCH_FIXED_TORCHRUN_V1"
PATH_REPLACEMENTS = {
    "DATA_PATH": '${DATASET_PATH:?"DATASET_PATH is required"}',
    "TOKENIZER_MODEL_PATH": '${TOKENIZER_PATH:?"TOKENIZER_PATH is required"}',
    "CHECKPOINT_PATH": '${CHECKPOINT_PATH:?"CHECKPOINT_PATH is required"}',
}
RUNTIME_BLOCK = r'''# Fixed-membership torchrun inputs supplied by PrimusBench.
: "${NNODES:?NNODES is required}"
: "${NODE_RANK:?NODE_RANK is required}"
: "${MASTER_ADDR:?MASTER_ADDR is required}"
: "${MASTER_PORT:?MASTER_PORT is required}"
: "${PRIMUSBENCH_ASSIGNED_HCU_COUNT:?allocation proof is required}"
NPROC_PER_NODE=${NPROC_PER_NODE:-${PRIMUSBENCH_ASSIGNED_HCU_COUNT}}
if (( NNODES < 1 || NODE_RANK < 0 || NODE_RANK >= NNODES || NPROC_PER_NODE < 1 )); then
    echo "invalid fixed torchrun topology" >&2
    exit 2
fi
if (( NPROC_PER_NODE > PRIMUSBENCH_ASSIGNED_HCU_COUNT )); then
    echo "NPROC_PER_NODE exceeds the attested HCU allocation" >&2
    exit 2
fi
WORLD_SIZE=$((NNODES * NPROC_PER_NODE))
RANK=0
LOCAL_RANK=0'''
LAUNCH_BLOCK = r'''# Direct fixed-membership torchrun; no MPI or run_*.sh wrapper.
if [[ "${profiling:-}" == "hip" ]]; then
    echo "hipprof wrapping is disabled in guided PrimusBench" >&2
    exit 2
fi
read -r -a PRIMUSBENCH_APP <<< "${APP}"
if [[ "${PRIMUSBENCH_APP[0]:-}" == "python" || "${PRIMUSBENCH_APP[0]:-}" == "python3" ]]; then
    PRIMUSBENCH_APP=("${PRIMUSBENCH_APP[@]:1}")
    if [[ "${PRIMUSBENCH_APP[0]:-}" == "-u" ]]; then
        PRIMUSBENCH_APP=("${PRIMUSBENCH_APP[@]:1}")
    fi
fi
echo "PrimusBench torchrun: nodes=${NNODES}, node_rank=${NODE_RANK}, processes_per_node=${NPROC_PER_NODE}"
exec torchrun \
    --nnodes="${NNODES}" \
    --node_rank="${NODE_RANK}" \
    --nproc_per_node="${NPROC_PER_NODE}" \
    --master_addr="${MASTER_ADDR}" \
    --master_port="${MASTER_PORT}" \
    --rdzv_backend=static \
    --max_restarts=0 \
    "${PRIMUSBENCH_APP[@]}"'''
CHECKPOINT_BLOCK = r'''CHECKPOINT_ARGS=()
if [[ "${MODEL_ENABLE_CHECKPOINT:-false}" == "true" ]]; then
    CHECKPOINT_ARGS+=(--load "${CHECKPOINT_PATH}")
fi
if [[ "${MODEL_ENABLE_SAVE:-false}" == "true" ]]; then
    : "${MODEL_CHECKPOINT_SAVE_PATH:?MODEL_CHECKPOINT_SAVE_PATH is required when save is enabled}"
    CHECKPOINT_ARGS+=(--save "${MODEL_CHECKPOINT_SAVE_PATH}")
fi
APP+=" ${CHECKPOINT_ARGS[*]}"
'''

SAFE_DEFAULTS = r''': "${profiling:=}"
: "${launch_with_binding:=}"
: "${WANDB_API_KEY:=}"
: "${WANDB_PROJECT:=}"
: "${WANDB_NAME:=}"'''


def normalize_safe_defaults(text: str) -> str:
    # Normalize managed paths regardless of the previous checkout directory.
    for variable, expression in PATH_REPLACEMENTS.items():
        text = re.sub(rf"^{variable}=.*$", lambda _: f"{variable}={expression}", text, flags=re.MULTILINE)
    text = re.sub(r'^MEGATRON_PATH=.*$', lambda _: 'MEGATRON_PATH="${MEGATRON_PATH:-${MEGATRON_SRC:-$(cd "${CURRENT_DIR}/../../.." && pwd)/Megatron-LM-das}}"', text, flags=re.MULTILINE)
    if SAFE_DEFAULTS in text:
        return text
    if MARKER not in text:
        return text
    return text.replace(MARKER + "\n", MARKER + "\n" + SAFE_DEFAULTS + "\n", 1)


def replace_runtime_block(text: str) -> str:
    patterns = (
        r"^DIST_URL=.*$",
        r"^DIST_PORT=.*$",
        r"^RANK=.*$",
        r"^LOCAL_RANK=.*$",
        r"^WORLD_SIZE=.*$",
    )
    lines = text.splitlines()
    indices = [index for index, line in enumerate(lines) if any(re.match(pattern, line) for pattern in patterns)]
    if indices:
        first, last = min(indices), max(indices)
        # These five assignments are contiguous in the supported examples.
        if last - first > 7:
            raise ValueError("distributed runtime assignments are not contiguous")
        lines[first : last + 1] = RUNTIME_BLOCK.splitlines()
        return "\n".join(lines) + "\n"
    # qwen3_8B already has a partial torchrun block; replace its definitions.
    start = next((i for i, line in enumerate(lines) if line.startswith("MASTER_ADDR=")), None)
    end = next((i for i, line in enumerate(lines) if "NODE_RANK must be set" in line), None)
    if start is None or end is None or end < start:
        raise ValueError("could not find distributed runtime block")
    lines[start : end + 1] = RUNTIME_BLOCK.splitlines()
    return "\n".join(lines) + "\n"


def rewrite(text: str, filename: str) -> str:
    text = text.replace("\r\n", "\n")
    text = text.replace("--use-qk-norm", "--qk-layernorm")
    text = re.sub(r"^\s+--(?:load|save)\s+\$CHECKPOINT_PATH\s*\n", "\n", text, flags=re.MULTILINE)
    if MARKER in text:
        # Replace the generated block as a unit, including older allocation inputs.
        text, count = re.subn(
            r"^# Fixed-membership torchrun inputs supplied by PrimusBench\.\n.*?^LOCAL_RANK=0$",
            lambda _: RUNTIME_BLOCK,
            text,
            flags=re.MULTILINE | re.DOTALL,
        )
        if count != 1:
            raise ValueError(f"{filename}: expected one managed torchrun runtime block")
        return normalize_safe_defaults(text)
    text = text.replace("#!/bin/bash\n", "#!/usr/bin/env bash\nset -euo pipefail\n" + MARKER + "\n", 1)
    for variable, expression in PATH_REPLACEMENTS.items():
        text = re.sub(rf"^{variable}=.*$", f"{variable}={expression}", text, flags=re.MULTILINE)
    if filename.replace("\\", "/").endswith("qwen3/train_qwen3_8B.sh"):
        text = re.sub(
            r"^MASTER_ADDR=\$\{MASTER_ADDR:-loadlhost\}[^\n]*\n.*?^GPUS_PER_NODE=[^\n]*\n",
            "",
            text,
            flags=re.MULTILINE | re.DOTALL,
        )
        text = re.sub(r"^export LAUNCH_BACKEND=.*\n", "", text, flags=re.MULTILINE)
        text = re.sub(
            r"^MPI_DISTRIBUTED_ARGS=\(.*?^\)\nTORCH_DISTRIBUTED_ARGS=\(.*?^\)\n",
            "",
            text,
            flags=re.MULTILINE | re.DOTALL,
        )
        text = re.sub(
            r'^MPIAPP=".*?^\s+"\n\nTORCHRUN_APP="torchrun \$\{TORCH_DISTRIBUTED_ARGS\[@\]\} \\\n',
            'APP="python -u ',
            text,
            flags=re.MULTILINE | re.DOTALL,
        )
    text = replace_runtime_block(text)
    text = re.sub(
        r"^\s+--(?:rank|world-size|local-rank|dist-url)\s+.*\n",
        "",
        text,
        flags=re.MULTILINE,
    )
    text = re.sub(
        r"(--train-iters)\s+(?:\$\{TRAIN_ITERS\}|[0-9]+)",
        r"\1 ${MODEL_TRAIN_ITERS:-20}",
        text,
    )
    if "requirements/env.sh" not in text:
        match = re.search(r"^(MEGATRON_PATH=.*)$", text, flags=re.MULTILINE)
        if not match:
            raise ValueError(f"{filename}: MEGATRON_PATH assignment not found")
        source = 'source "${MEGATRON_PATH}/requirements/env.sh"'
        text = text[: match.end()] + "\n" + source + text[match.end() :]
    profiling = re.search(r"^if \[\[ \$profiling == \"torch\" \]\]; then", text, flags=re.MULTILINE)
    if not profiling:
        raise ValueError(f"{filename}: profiling block not found")
    text = text[: profiling.start()] + CHECKPOINT_BLOCK + "\n" + text[profiling.start() :]
    generic = re.compile(r"#for hygon cpu\s*\n\$\{launch_with_binding\} \$\{LOCAL_RANK\} \$\{APP\}\s*\Z")
    special = re.compile(r"#for hygon cpu\s*\nif \[\[ \"\$launch_backend\".*\Z", re.DOTALL)
    if generic.search(text):
        text = generic.sub(LAUNCH_BLOCK + "\n", text)
    elif special.search(text):
        text = special.sub(LAUNCH_BLOCK + "\n", text)
    else:
        raise ValueError(f"{filename}: legacy launch tail not found")
    return normalize_safe_defaults(text)


def rewrite_env(text: str) -> str:
    text = text.replace("\r\n", "\n")
    text = text.replace("$PYTHONPATH", "${PYTHONPATH:-}")
    text = text.replace("$LD_LIBRARY_PATH", "${LD_LIBRARY_PATH:-}")
    text = re.sub(
        r"^export NCCL_TOPO_FILE=.*$",
        'if [[ "${PRIMUSBENCH_USE_STATIC_TOPOLOGY:-false}" == "true" ]]; then\n'
        '    export NCCL_TOPO_FILE="${PRIMUSBENCH_NCCL_TOPO_FILE:-${MEGATRON_PATH}/requirements/topo-508-shca.xml}"\n'
        '    if [[ ! -r "${NCCL_TOPO_FILE}" ]]; then\n'
        '        echo "SHCA topology file is not readable: ${NCCL_TOPO_FILE}" >&2\n'
        '        return 2 2>/dev/null || exit 2\n'
        '    fi\n'
        'else\n'
        '    unset NCCL_TOPO_FILE\n'
        'fi',
        text,
        flags=re.MULTILINE,
    )
    return text


def main() -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument("root", type=Path, help="PrimusBench root containing examples/")
    parser.add_argument("--megatron-root", type=Path, help="Independent Megatron code root")
    parser.add_argument("--apply", action="store_true")
    parser.add_argument("--backup-root", type=Path)
    parser.add_argument("--topology-source", type=Path)
    args = parser.parse_args()
    root = args.root.resolve()
    files = sorted((root / "examples").glob("**/train_*.sh"))
    if not files:
        raise SystemExit(f"no training scripts found under {root}/examples")
    changed: list[tuple[Path, str, str]] = []
    for file in files:
        before = file.read_text(encoding="utf-8")
        after = rewrite(before, str(file.relative_to(root)))
        if before != after:
            changed.append((file, before, after))
    env_path = (args.megatron_root or root.parent / "Megatron-LM-das").resolve() / "requirements" / "env.sh"
    env_before = env_path.read_text(encoding="utf-8")
    env_after = rewrite_env(env_before)
    if not args.apply:
        for file, before, after in changed:
            sys.stdout.writelines(
                difflib.unified_diff(
                    before.splitlines(True), after.splitlines(True),
                    fromfile=str(file.relative_to(root)), tofile=str(file.relative_to(root)) + ".primusbench",
                )
            )
        print(f"would change {len(changed)} scripts", file=sys.stderr)
        return 0
    backup = args.backup_root
    if backup is None:
        stamp = datetime.now(timezone.utc).strftime("%Y%m%dT%H%M%SZ")
        backup = root.parent / f"{root.name}.primusbench-backup-{stamp}"
    if backup.exists():
        raise SystemExit(f"backup already exists: {backup}")
    (backup / "requirements").mkdir(parents=True)
    shutil.copytree(root / "examples", backup / "examples")
    shutil.copy2(env_path, backup / "requirements" / "env.sh")
    for file, _before, after in changed:
        file.write_text(after, encoding="utf-8", newline="\n")
        file.chmod(0o755)
    env_path.write_text(env_after, encoding="utf-8", newline="\n")
    env_path.chmod(0o644)
    if args.topology_source is not None:
        topology = args.topology_source.resolve()
        if not topology.is_file():
            raise SystemExit(f"topology source is unavailable: {topology}")
        shutil.copy2(topology, env_path.parent / "topo-508-shca.xml")
        (env_path.parent / "topo-508-shca.xml").chmod(0o644)
    failures = []
    for file in files:
        checked = subprocess.run(["bash", "-n", str(file)], check=False, capture_output=True, text=True)
        if checked.returncode:
            failures.append(f"{file}: {checked.stderr}")
    if failures:
        raise SystemExit("bash syntax validation failed:\n" + "\n".join(failures))
    print(f"changed={len(changed)} backup={backup}")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
