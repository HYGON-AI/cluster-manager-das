#!/usr/bin/env python3
"""Check the actual release images before a Helm upgrade; no cluster access."""
import argparse
import hashlib
import json
import subprocess


ANALYSIS_CHECK = r'''
import hashlib,json,sys
from pathlib import Path
sys.path.insert(0, "/app/parser")
from rules import RuleEngine
from verl_rules import parse_verl
binary=Path("/app/training-analysis").read_bytes()
for marker in [b"ray-submitter-log-hang", b"raySubmitterHang", b"raySuccessReview"]:
    assert marker in binary, "missing release capability: "+marker.decode()
item={"evidenceId":"release-header", "eventTime":"2026-11-19T00:00:00Z",
      "message":"(Worker pid=1) ERROR 11-19 08:00:00 [engine.py:10] Traceback (most recent call last):",
      "pod":"submitter", "podUid":"pod-1", "container":"main", "containerId":"container-1",
      "sessionScope":"release-check", "stream":"stderr", "node":"node-1", "role":"submitter",
      "index":"logs-test", "indexUuid":"index-1", "seqNo":1, "documentId":"document-1"}
observations=RuleEngine(multiline_enabled=False).analyze(item)
assert len(observations)==1 and observations[0]["rule"]=="python-traceback", observations
assert observations[0]["locator"]["documentId"]=="document-1", observations
assert observations[0]["evidenceId"]=="release-header", observations
print(json.dumps({"binarySHA256":hashlib.sha256(binary).hexdigest(),
 "capabilities":["ray-submitter-log-hang","traceback-header-locator","verl-parser"]}))
'''


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--analysis-image', required=True)
    parser.add_argument('--job-manager-image', required=True)
    args = parser.parse_args()
    result = subprocess.run(
        ['docker', 'run', '--rm', '--network', 'none', '--entrypoint', 'python3',
         args.analysis_image, '-c', ANALYSIS_CHECK],
        stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True,
    )
    if result.returncode:
        reason = next((s for s in result.stderr.splitlines() if 'AssertionError:' in s), result.stderr.strip())
        raise SystemExit(f'analysis image {args.analysis_image} rejected: {reason}')
    analyzer = json.loads(result.stdout)
    manager = subprocess.run(
        ['docker', 'run', '--rm', '--network', 'none', '--entrypoint', 'cat',
         args.job_manager_image, '/opt/primus-safe/job-manager/job_manager'],
        check=True, stdout=subprocess.PIPE,
    ).stdout
    manager_capabilities = {
        'ray-submitter-hang': [b'RayJobHangTimeout', b'raySubmitterHangDecision'],
        'pending-node-taint-details': [
            b'pendingNodeReason', b'matchesPendingNodeConstraints',
            '没有可调度节点'.encode('utf-8'),
        ],
    }
    for capability, markers in manager_capabilities.items():
        assert all(marker in manager for marker in markers), (
            f'job-manager image lacks {capability}'
        )
    print(json.dumps({'analysisImage': args.analysis_image, 'analysis': analyzer,
                     'jobManagerImage': args.job_manager_image,
                     'jobManagerSHA256': hashlib.sha256(manager).hexdigest(),
                     'jobManagerCapabilities': list(manager_capabilities)}, indent=2))


if __name__ == '__main__':
    main()
