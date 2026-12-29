#!/usr/bin/env python3

import argparse
import json
import subprocess
import sys
from datetime import datetime, timezone
from pathlib import Path


def now_iso():
    return datetime.now(timezone.utc).isoformat()


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("log_file", type=Path)
    parser.add_argument(
        "--worker",
        default="./worker.py",
        help="training-analysis parser worker 路径",
    )
    parser.add_argument("--pod", default="demo-worker-0")
    parser.add_argument("--pod-uid", default="demo-pod-uid")
    parser.add_argument("--container-id", default="demo-container-id")
    args = parser.parse_args()

    process = subprocess.Popen(
        [sys.executable, args.worker],
        stdin=subprocess.PIPE,
        stdout=subprocess.PIPE,
        stderr=subprocess.PIPE,
        text=True,
        bufsize=1,
    )

    try:
        # 读取 worker ready 消息
        ready = json.loads(process.stdout.readline())
        if ready.get("type") != "ready":
            raise RuntimeError(f"parser worker 启动失败: {ready}")

        parser_state = {}

        with args.log_file.open("r", encoding="utf-8", errors="replace") as log:
            for line_number, line in enumerate(log, start=1):
                record = {
                    "evidenceId": f"{args.log_file}:{line_number}",
                    "eventTime": now_iso(),
                    "message": line.rstrip("\r\n"),
                    "pod": args.pod,
                    "podUid": args.pod_uid,
                    "containerId": args.container_id,
                    "stream": "stderr",
                    "node": "demo-node",
                    "role": "worker",
                    "replicaIndex": 0,
                }

                request = {
                    "type": "batch",
                    "id": str(line_number),
                    "sessionScope": "local-test-session",
                    "multilineEnabled": True,
                    "parserState": parser_state,
                    "records": [record],
                }

                process.stdin.write(json.dumps(request, ensure_ascii=False) + "\n")
                process.stdin.flush()

                response = json.loads(process.stdout.readline())

                if response.get("type") == "error":
                    raise RuntimeError(response.get("error"))

                if response.get("type") != "result":
                    raise RuntimeError(f"未知 parser 响应: {response}")

                # 必须保存状态，否则下一行无法继续拼接 traceback
                parser_state = response.get("nextState", {})

                for observation in response.get("observations", []):
                    print(
                        json.dumps(
                            observation,
                            ensure_ascii=False,
                            separators=(",", ":"),
                        )
                    )

        print(
            f"\n解析完成，剩余 traceback 状态数: {len(parser_state)}",
            file=sys.stderr,
        )

    finally:
        if process.stdin:
            process.stdin.close()

        process.wait(timeout=5)


if __name__ == "__main__":
    main()