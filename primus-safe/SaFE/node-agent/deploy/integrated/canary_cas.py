#!/usr/bin/env python3
"""Update only this canary's state; retry confirmed object-version conflicts."""

import argparse
import copy
import json
import subprocess
import sys
import time


class CanaryError(RuntimeError):
    pass


def kubectl(args):
    return subprocess.run(["kubectl", *args, "--request-timeout=15s"],
                          text=True, capture_output=True)


def read_object(target, run):
    result = run(["get", *target, "-o", "json"])
    if result.returncode:
        raise CanaryError(result.stderr.strip())
    return json.loads(result.stdout)


def checked_object(target, uid, run):
    obj = read_object(target, run)
    if obj["metadata"]["uid"] != uid or obj["metadata"].get("deletionTimestamp"):
        raise CanaryError("canary target was replaced or is being deleted")
    return obj


def make_patch(obj, operation, args):
    patch = [
        {"op": "test", "path": "/metadata/uid", "value": args.uid},
        {"op": "test", "path": "/metadata/resourceVersion",
         "value": obj["metadata"]["resourceVersion"]},
    ]
    if operation.startswith("condition-"):
        conditions = copy.deepcopy(obj.get("status", {}).get("conditions", []))
        matching = [c for c in conditions if c["type"] == args.condition_type]
        if operation == "condition-add":
            if matching:
                raise CanaryError("canary Condition appeared concurrently")
            stamp = time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime())
            conditions.append(dict(type=args.condition_type, status="True",
                                   reason=args.reason, message=args.message,
                                   lastHeartbeatTime=stamp, lastTransitionTime=stamp))
        else:
            if not matching:
                return []
            if any(c.get("reason") != args.reason or c.get("message") != args.message
                   for c in matching):
                raise CanaryError("canary Condition belongs to another attempt")
            conditions = [c for c in conditions if c["type"] != args.condition_type]
        patch.append({"op": "add", "path": "/status/conditions", "value": conditions})
    else:
        data = obj.get("data", {})
        path = "/data/" + args.key.replace("~", "~0").replace("/", "~1")
        if operation == "policy-add":
            for value in data.values():
                try:
                    policy = json.loads(value)
                except (ValueError, TypeError):
                    continue
                if isinstance(policy, dict) and str(policy.get("id", "")) == args.monitor_id:
                    raise CanaryError("reserved canary policy ID appeared concurrently")
            if args.key in data:
                raise CanaryError("canary policy key appeared concurrently")
            if "data" not in obj:
                patch.append({"op": "add", "path": "/data", "value": {}})
            patch.append({"op": "add", "path": path, "value": args.value})
        else:
            if args.key not in data:
                return []
            if data[args.key] != args.value:
                raise CanaryError("canary policy value changed; refusing cleanup")
            patch.extend([{"op": "test", "path": path, "value": args.value},
                          {"op": "remove", "path": path}])
    return patch


def mutate(args, run=kubectl, sleep=time.sleep, attempts=8):
    is_node = args.operation.startswith("condition-")
    target = ["node", args.node] if is_node else ["configmap", "primus-safe-fault", "-n", args.namespace]
    for attempt in range(attempts):
        obj = checked_object(target, args.uid, run)
        patch = make_patch(obj, args.operation, args)
        if not patch:
            return
        command = ["patch", *target, "--type=json", "-p", json.dumps(patch)]
        if is_node:
            command.append("--subresource=status")
        result = run(command)
        if result.returncode == 0:
            return
        error = result.stderr.strip()
        # JSON Patch test failures are returned as 422 by some API servers.
        # Never retry an authorization, validation, transport or timeout error
        # just because another writer happened to update the object as well.
        conflict = any(text in error.lower() for text in (
            "conflict", "test failed", "test operation does not apply",
            "the server rejected our request due to an error in our request"))
        if not conflict:
            raise CanaryError(error)
        latest = checked_object(target, args.uid, run)
        if latest["metadata"]["resourceVersion"] == obj["metadata"]["resourceVersion"]:
            raise CanaryError(error)
        # Revalidate ownership before retrying with freshly read state.
        make_patch(latest, args.operation, args)
        if attempt + 1 == attempts:
            raise CanaryError(f"{args.operation}: object kept changing after {attempts} attempts: {error}")
        print(f"[node-agent RM canary] {args.operation}: object changed; retry {attempt + 1}/{attempts - 1}",
              file=sys.stderr)
        sleep(min(0.2 * (attempt + 1), 1.0))


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("operation", choices=["condition-add", "condition-remove", "policy-add", "policy-remove"])
    parser.add_argument("--uid", required=True)
    parser.add_argument("--node", default="")
    parser.add_argument("--namespace", default="primus-safe")
    parser.add_argument("--condition-type", default="")
    parser.add_argument("--reason", default="")
    parser.add_argument("--message", default="")
    parser.add_argument("--key", default="")
    parser.add_argument("--value", default="")
    parser.add_argument("--monitor-id", default="990")
    args = parser.parse_args()
    try:
        mutate(args)
    except (CanaryError, ValueError, KeyError) as error:
        print(f"[node-agent RM canary] ERROR: {error}", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())

