"""Pin an attested lookup image to the immutable identity reported by CRI."""
import argparse
import re

SHA = r"sha256:[0-9a-f]{64}"
DIGEST_REFERENCE = rf"[a-zA-Z0-9][a-zA-Z0-9._:/-]*@{SHA}"


def immutable_reference(lookup: str, runtime_id: str) -> str:
    # Registry input is already manifest pinned; CRI may report its config ID.
    if re.fullmatch(DIGEST_REFERENCE, lookup):
        return lookup
    value = runtime_id
    for prefix in ("docker-pullable://", "docker://", "containerd://", "cri-o://"):
        if value.startswith(prefix):
            value = value[len(prefix):]
            break
    if re.fullmatch(SHA, value) or re.fullmatch(DIGEST_REFERENCE, value):
        return value
    raise ValueError("runtime did not report a supported immutable image ID")


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("--lookup", required=True)
    parser.add_argument("--runtime-id", required=True)
    args = parser.parse_args()
    try:
        print(immutable_reference(args.lookup, args.runtime_id))
    except ValueError as error:
        parser.exit(1, f"{error}\n")
