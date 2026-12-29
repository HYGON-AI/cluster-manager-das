#!/usr/bin/env python3
"""Reconstruct the exact stored Helm chart/config without printing secrets."""

import argparse
import base64
import gzip
import json
import os
import pathlib
import stat
import sys
import yaml


def fail(message: str) -> None:
    raise ValueError(message)


def safe_relative(name: str) -> pathlib.PurePosixPath:
    path = pathlib.PurePosixPath(name)
    if path.is_absolute() or ".." in path.parts or not path.parts:
        fail(f"unsafe chart path: {name}")
    return path


def write_file(root: pathlib.Path, name: str, data: bytes, mode: int = 0o600) -> None:
    relative = safe_relative(name)
    target = root.joinpath(*relative.parts)
    target.parent.mkdir(parents=True, exist_ok=True, mode=0o700)
    if target.exists() or target.is_symlink():
        fail(f"duplicate reconstructed chart path: {name}")
    descriptor = os.open(target, os.O_WRONLY | os.O_CREAT | os.O_EXCL, mode)
    with os.fdopen(descriptor, "wb") as stream:
        stream.write(data)
        stream.flush()
        os.fsync(stream.fileno())


def decode_release(secret: dict) -> dict:
    encoded = secret.get("data", {}).get("release")
    if not isinstance(encoded, str):
        fail("Secret has no data.release")
    raw = base64.b64decode(encoded, validate=True)
    if not raw.startswith(b"\x1f\x8b"):
        try:
            decoded = base64.b64decode(raw, validate=True)
            if decoded.startswith(b"\x1f\x8b"):
                raw = decoded
        except Exception:
            pass
    if raw.startswith(b"\x1f\x8b"):
        raw = gzip.decompress(raw)
    value = json.loads(raw)
    if not isinstance(value, dict) or not isinstance(value.get("chart"), dict) or not isinstance(value.get("config"), dict):
        fail("decoded Helm release has no chart/config object")
    return value


def main() -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument("--secret-json", required=True)
    parser.add_argument("--chart-out", required=True)
    parser.add_argument("--config-out", required=True)
    parser.add_argument("--manifest-out", required=True)
    parser.add_argument("--hooks-out", required=True)
    args = parser.parse_args()
    try:
        output = pathlib.Path(args.chart_out)
        if output.exists() or output.is_symlink():
            fail("chart output must not exist")
        output.mkdir(parents=True, mode=0o700)
        secret_path = pathlib.Path(args.secret_json)
        if not stat.S_ISREG(secret_path.lstat().st_mode):
            fail("Secret input is not a regular file")
        release = decode_release(json.loads(secret_path.read_text(encoding="utf-8")))
        chart = release["chart"]
        metadata = dict(chart.get("metadata") or {})
        metadata.pop("dependencies", None)
        write_file(output, "Chart.yaml", yaml.safe_dump(metadata, sort_keys=False, allow_unicode=True).encode())
        write_file(output, "values.yaml", yaml.safe_dump(chart.get("values") or {}, sort_keys=False, allow_unicode=True).encode())
        if chart.get("schema") is not None:
            write_file(output, "values.schema.json", json.dumps(chart["schema"], sort_keys=True, separators=(",", ":")).encode())
        for item in list(chart.get("templates") or []) + list(chart.get("files") or []):
            name = item.get("name")
            data = item.get("data")
            if not isinstance(name, str) or not isinstance(data, str):
                fail("chart template/file record is invalid")
            write_file(output, name, base64.b64decode(data, validate=True))
        config_path = pathlib.Path(args.config_out)
        config_path.write_text(yaml.safe_dump(release["config"], sort_keys=True, allow_unicode=True), encoding="utf-8")
        os.chmod(config_path, 0o600)
        manifest_path = pathlib.Path(args.manifest_out)
        manifest_path.write_text(release.get("manifest") or "", encoding="utf-8")
        os.chmod(manifest_path, 0o600)
        hooks_path = pathlib.Path(args.hooks_out)
        hooks_path.write_text(json.dumps(release.get("hooks") or [], ensure_ascii=False, sort_keys=True), encoding="utf-8")
        os.chmod(hooks_path, 0o600)
        print(json.dumps({"release": release.get("name"), "namespace": release.get("namespace"), "version": release.get("version"),
                          "templates": len(chart.get("templates") or []), "files": len(chart.get("files") or []),
                          "hooks": len(release.get("hooks") or [])}, sort_keys=True))
    except (OSError, ValueError, json.JSONDecodeError, yaml.YAMLError) as exc:
        print(f"Helm release reconstruction failed: {exc}", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
