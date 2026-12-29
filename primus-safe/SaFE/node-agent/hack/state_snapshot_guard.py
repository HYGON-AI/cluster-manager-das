#!/usr/bin/env python3
"""Safely materialize the small state subset exported by a trusted Agent Pod."""

from __future__ import annotations

import argparse
import os
import re
import sys
import tarfile
from pathlib import Path, PurePosixPath


MAX_MEMBER_BYTES = 16 * 1024 * 1024
MAX_TOTAL_BYTES = 64 * 1024 * 1024
SAFE_COMPONENT = re.compile(r"^[A-Za-z0-9._-]+$")


class SnapshotError(ValueError):
    pass


def _parts(raw_name: str) -> tuple[str, ...]:
    name = raw_name[2:] if raw_name.startswith("./") else raw_name
    path = PurePosixPath(name)
    parts = path.parts
    if not name or path.is_absolute() or not 1 <= len(parts) <= 3:
        raise SnapshotError(f"unsafe archive path: {raw_name!r}")
    if any(part in {"", ".", ".."} or not SAFE_COMPONENT.fullmatch(part) for part in parts):
        raise SnapshotError(f"unsafe archive path component: {raw_name!r}")
    return parts


def _allowed(parts: tuple[str, ...], *, is_dir: bool, is_file: bool) -> bool:
    if len(parts) == 1:
        return is_dir
    if len(parts) == 2:
        return ((parts[1] in {"fsm", "pending-observation"} and is_dir) or
                (parts[1] == "state-transition.wal" and is_file))
    if parts[1] == "fsm":
        return is_file and parts[2].endswith(".json")
    if parts[1] == "pending-observation":
        return is_file
    return False


def extract(archive: Path, destination: Path) -> None:
    if archive.is_symlink() or not archive.is_file():
        raise SnapshotError("archive must be a regular non-symlink file")
    if destination.is_symlink() or not destination.is_dir() or any(destination.iterdir()):
        raise SnapshotError("destination must be an empty non-symlink directory")

    seen: set[tuple[str, ...]] = set()
    total = 0
    with tarfile.open(archive, mode="r:*") as bundle:
        members = bundle.getmembers()
        for member in members:
            parts = _parts(member.name)
            if parts in seen:
                raise SnapshotError(f"duplicate archive member: {member.name!r}")
            seen.add(parts)
            if member.issym() or member.islnk() or not _allowed(
                    parts, is_dir=member.isdir(), is_file=member.isfile()):
                raise SnapshotError(f"unexpected archive member: {member.name!r}")
            if member.size < 0 or member.size > MAX_MEMBER_BYTES:
                raise SnapshotError(f"archive member exceeds size limit: {member.name!r}")
            total += member.size
            if total > MAX_TOTAL_BYTES:
                raise SnapshotError("state snapshot exceeds total size limit")

        for member in sorted(members, key=lambda item: (len(_parts(item.name)), _parts(item.name))):
            parts = _parts(member.name)
            target = destination.joinpath(*parts)
            if member.isdir():
                target.mkdir(mode=0o700, parents=True, exist_ok=True)
                os.chmod(target, 0o700)
                continue
            target.parent.mkdir(mode=0o700, parents=True, exist_ok=True)
            source = bundle.extractfile(member)
            if source is None:
                raise SnapshotError(f"cannot read archive member: {member.name!r}")
            with target.open("xb") as output:
                remaining = member.size
                while remaining:
                    chunk = source.read(min(1024 * 1024, remaining))
                    if not chunk:
                        raise SnapshotError(f"truncated archive member: {member.name!r}")
                    output.write(chunk)
                    remaining -= len(chunk)
                if source.read(1):
                    raise SnapshotError(f"oversized archive member stream: {member.name!r}")
                output.flush()
                os.fsync(output.fileno())
            os.chmod(target, 0o600)


def main() -> int:
    parser = argparse.ArgumentParser()
    subparsers = parser.add_subparsers(dest="command", required=True)
    extract_parser = subparsers.add_parser("extract")
    extract_parser.add_argument("--archive", type=Path, required=True)
    extract_parser.add_argument("--destination", type=Path, required=True)
    args = parser.parse_args()
    try:
        extract(args.archive, args.destination)
    except (OSError, tarfile.TarError, SnapshotError) as exc:
        print(f"state snapshot validation failed: {exc}", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
